package testframework

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"net"
	"os"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// WaitFunc returns just a bool value to check if
// the desired conditions are met.
type WaitFunc func() bool

// WaitFuncWithErr returns a bool value to check if
// the desired conditions are met. Also returns an
// error.
type WaitFuncWithErr func() (bool, error)

// WaitFor takes a WaitFunc and checks for true every
// 100ms.
func WaitFor(f WaitFunc, timeout time.Duration) error {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case <-timer.C:
			return fmt.Errorf("WaitFor reached timeout with %s",
				runtime.FuncForPC(uintptr(reflect.ValueOf(f).Pointer())).Name())
		default:
			if f() {
				return nil
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
}

// WaitForWithErr takes a WaitFuncWithErr and checks for true every
// 100ms.
func WaitForWithErr(f WaitFuncWithErr, timeout time.Duration) error {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case <-timer.C:
			return fmt.Errorf("WaitFor reached timeout with %v", f)
		default:
			ok, err := f()
			if err != nil {
				return err
			}
			if ok {
				return nil
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
}

// RequireWaitForBalanceChange waits for a change from the before value until
// timeout. Fatals the test.
func RequireWaitForBalanceChange(t *testing.T, node LightningNode, scid string, before uint64, timeout time.Duration) {
	if err := waitForBalanceChange(t, node, scid, before, timeout); err != nil {
		t.Fatalf("expected: balance change from: %d", before)
	}
}

// AssertWaitForBalanceChange waits for a change form the before value until
// timeout. Returns false if timeout was triggered and fails the test.
func AssertWaitForBalanceChange(t *testing.T, node LightningNode, scid string, before uint64, timeout time.Duration) bool {
	err := waitForBalanceChange(t, node, scid, before, timeout)
	if err != nil {
		t.Logf("expected balance change from: %d", before)
		t.Fail()
		return false
	}
	return true
}

func waitForBalanceChange(t *testing.T, node LightningNode, scid string, before uint64, timeout time.Duration) error {
	return WaitFor(func() bool {
		current, err := node.GetChannelBalanceSat(scid)
		if err != nil {
			t.Fatalf("got err %v", err)
		}

		return current != before
	}, timeout)
}

func AssertWaitForChannelBalance(t *testing.T, node LightningNode, scid string, expected, delta float64, timeout time.Duration) bool {
	actual, err := waitForChannelBalance(t, node, scid, expected, delta, timeout)
	if err != nil {
		t.Logf("expected: %d, got: %d", uint64(expected), uint64(actual))
		t.Fail()
		return false
	}
	return true
}

func AssertOnchainBalanceInDelta(t *testing.T,
	node LightningNode, expected, delta uint64, timeout time.Duration) {
	var actual uint64
	t.Helper()
	err := WaitFor(func() bool {
		var err error
		actual, err = node.GetBtcBalanceSat()
		require.NoError(t, err)
		if expected >= actual {
			return expected-actual <= delta
		} else {
			return actual-expected <= delta
		}
	}, timeout)
	if err != nil {
		t.Errorf("expected: %d, got: %d, err: %v", expected, actual, err)
	}
}

func RequireWaitForChannelBalance(t *testing.T, node LightningNode, scid string, expected, delta float64, timeout time.Duration) {
	actual, err := waitForChannelBalance(t, node, scid, expected, delta, timeout)
	if err != nil {
		t.Fatalf("expected: %d, got: %d", uint64(expected), uint64(actual))
	}
}

func waitForChannelBalance(t *testing.T, node LightningNode, scid string, expected, delta float64, timeout time.Duration) (float64, error) {
	var err error
	var actual uint64
	err = WaitFor(func() bool {
		actual, err = node.GetChannelBalanceSat(scid)
		if err != nil {
			t.Fatalf("got err %v", err)
		}

		dt := float64(expected) - float64(actual)
		return !(dt > delta) && !(dt < -delta)
	}, timeout)
	return float64(actual), err
}

type PortMap struct {
	sync.Mutex
	ports map[int]struct{}
}

var usedPorts = &PortMap{ports: make(map[int]struct{})}

// A port is picked by binding it, closing the listener and handing the number
// to a daemon, which binds it itself some time later. The port is unbound in
// between, so anything on the machine can take it.
//
// That makes the kernel's ephemeral range a bad place to pick from: every
// outbound connection the daemons make draws a source port from it, and one
// of those can land on a port that has been handed out but not yet bound. The
// test then sees a daemon that never answers, an EOF from an rpc call, or a
// connection refused, none of which say anything about the code under test.
//
// Pick from a band below the ephemeral range instead. Nothing on the machine
// allocates there without being told to.
var (
	portBandOnce sync.Once
	portBandLow  int
	portBandHigh int
)

// portBand returns the range ports are picked from, kept clear of the
// kernel's ephemeral range.
func portBand() (int, int) {
	portBandOnce.Do(func() {
		portBandLow, portBandHigh = 15000, 30000

		b, err := os.ReadFile("/proc/sys/net/ipv4/ip_local_port_range")
		if err != nil {
			// Not Linux, or not readable. The default band is below the
			// usual ephemeral ranges.
			return
		}
		var lo, hi int
		if _, err := fmt.Sscan(string(b), &lo, &hi); err != nil {
			return
		}
		if lo <= portBandHigh {
			portBandHigh = lo - 1
			if portBandLow >= portBandHigh {
				portBandLow = portBandHigh - 5000
			}
		}
	})
	return portBandLow, portBandHigh
}

// GetFreePort returns a port no other caller has been given and that nothing
// was listening on when it was checked.
func GetFreePort() (int, error) {
	low, high := portBand()
	if low >= high {
		return 0, fmt.Errorf("no usable port band: %d-%d", low, high)
	}

	span := big.NewInt(int64(high - low + 1))
	for range 1000 {
		n, err := rand.Int(rand.Reader, span)
		if err != nil {
			return 0, err
		}
		port := low + int(n.Int64())

		usedPorts.Lock()
		if _, taken := usedPorts.ports[port]; taken {
			usedPorts.Unlock()
			continue
		}
		// Claim it before the bind check, so that a port something else
		// holds is not handed to another caller either.
		usedPorts.ports[port] = struct{}{}
		usedPorts.Unlock()

		l, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
		if err != nil {
			// In use by something outside these tests. It stays claimed.
			continue
		}
		l.Close()
		return port, nil
	}
	return 0, fmt.Errorf("could not find a free port in %d-%d in 1000 tries", low, high)
}

func FreePort(port int) {
	usedPorts.Lock()
	defer usedPorts.Unlock()
	delete(usedPorts.ports, port)
}

func GenerateRandomString(n int) (string, error) {
	const letters = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz-"
	ret := make([]byte, n)
	for i := 0; i < n; i++ {
		num, err := rand.Int(rand.Reader, big.NewInt(int64(len(letters))))
		if err != nil {
			return "", err
		}
		ret[i] = letters[num.Int64()]
	}

	return string(ret), nil
}

type IdGetter interface {
	NextId() int
}

type IntIdGetter struct {
	sync.Mutex
	nextId int
}

func (i *IntIdGetter) NextId() int {
	i.Lock()
	defer i.Unlock()
	i.nextId++
	return i.nextId
}

func GenerateToLiquidWallet(node *LiquidNode, walletName string, bitcoin float64) error {
	err := SwitchWallet(node, walletName)
	if err != nil {
		return fmt.Errorf("SwitchWallet() got err %w", err)
	}

	r, err := node.Call("getnewaddress")
	if err != nil {
		return fmt.Errorf("Call(getnewaddress) got err %w", err)
	}
	addr, err := r.GetString()
	if err != nil {
		return fmt.Errorf("could not get address string from response")
	}

	err = SwitchWallet(node, node.WalletName)
	if err != nil {
		return fmt.Errorf("SwitchWallet(%s) got err %w", node.WalletName, err)
	}

	_, err = node.Rpc.Call("sendtoaddress", addr, bitcoin, "", "", false, false, 1, "UNSET")
	if err != nil {
		return fmt.Errorf("Call(sendtoaddress, %s, 10) got err %w", addr, err)
	}

	_, err = node.Rpc.Call("generatetoaddress", 6, LBTC_BURN)
	if err != nil {
		return fmt.Errorf("Call(generatetoaddress, 6, %s) got err %w", LBTC_BURN, err)
	}

	return nil
}

func SwitchWallet(node *LiquidNode, walletName string) error {
	_, err := node.Rpc.Call("loadwallet", walletName)
	if err != nil {
		return fmt.Errorf("Call(\"loadwallet\") %w", err)
	}

	node.RpcProxy.UpdateServiceUrl(fmt.Sprintf("http://127.0.0.1:%d/wallet/%s", node.RpcPort, walletName))
	return nil
}

func BalanceChannel5050(node, peer *CLightningNode, scid string) error {
	funds, err := node.Rpc.ListFunds()
	if err != nil {
		return fmt.Errorf("ListFunds() %w", err)
	}

	for _, ch := range funds.Channels {
		if ch.ShortChannelId == scid {
			// We have to split the invoices so that they succeed.
			// Todo: need a better solution here.
			amt := (ch.ChannelTotalSatoshi/2 - ch.ChannelSatoshi) / 2
			for i := 0; i < 2; i++ {
				var labelBytes = make([]byte, 5)
				_, err = rand.Read(labelBytes)
				if err != nil {
					return fmt.Errorf("rand.Read() %w", err)
				}

				inv, err := node.Rpc.Invoice(amt*1000, string(labelBytes), "move-balance")
				if err != nil {
					return fmt.Errorf("Invoice() %w", err)
				}

				_, err = peer.Rpc.PayBolt(inv.Bolt11)
				if err != nil {
					return fmt.Errorf("PayBolt() %w", err)
				}
			}

			err = WaitForWithErr(func() (bool, error) {
				funds, err := node.Rpc.ListFunds()
				if err != nil {
					return false, err
				}
				for _, ch := range funds.Channels {
					if ch.ShortChannelId == scid {
						dt := float64(ch.ChannelTotalSatoshi)/2 - float64(ch.ChannelSatoshi)
						return !(dt > 1.) && !(dt < -1.), nil
					}
				}
				return false, fmt.Errorf("channel not found %s", scid)
			}, TIMEOUT)

			if err != nil {
				return err
			}
			return nil
		}
	}
	return fmt.Errorf("channel not found %s", scid)
}

func SplitLnAddr(addr string) (string, string, int, error) {
	parts := strings.Split(addr, "@")
	if len(parts) != 2 {
		return "", "", 0, fmt.Errorf("can not split addr `@` %s", addr)
	}
	p := strings.Split(parts[1], ":")
	if len(p) != 2 {
		return "", "", 0, fmt.Errorf("can not split addr `:` %s", addr)
	}
	port, err := strconv.Atoi(p[1])
	if err != nil {
		return "", "", 0, fmt.Errorf("Atoi() %w", err)
	}
	return parts[0], p[0], port, nil
}
