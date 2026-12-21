package test

import (
	"context"
	"math"
	"os"
	"testing"
	"time"

	"github.com/elementsproject/peerswap/clightning"
	"github.com/elementsproject/peerswap/peerswaprpc"
	"github.com/elementsproject/peerswap/premium"
	"github.com/elementsproject/peerswap/swap"
	"github.com/elementsproject/peerswap/testframework"
)

// Failure log dumping is consolidated via DumpOnFailure in test/failuredump.go

// requestReportGrace is how long a cleanup waits for a swap request that is
// still in flight to answer the cancelled context, so that its error can be
// reported. The request is already cancelled by then, so this only covers the
// hand off from the goroutine.
const requestReportGrace = 5 * time.Second

// reportRequestError reports what a swap request returned once the test ends.
//
// A case that does not check the response still has to say what the request
// returned. A swap that is coop closed or refunded over csv ends in an error
// for the caller, so the error can not be asserted on, but dropping it hides a
// request that never started a swap at all: the test then waits out its
// timeout for an opening transaction that was never going to come, and reports
// that timeout instead of the reason for it.
//
// Call this before registering the cleanup that cancels the request, so that
// the cancel runs first and this one can collect the error.
func reportRequestError(t *testing.T, what string) chan<- error {
	t.Helper()

	done := make(chan error, 1)
	t.Cleanup(func() {
		select {
		case err := <-done:
			if err != nil {
				t.Logf("the %s request returned: %v", what, err)
			}
		case <-time.After(requestReportGrace):
			t.Logf("the %s request had not returned when the test ended", what)
		}
	})

	return done
}

func startClnLwkSwap(t *testing.T, params *testParams, checkResp bool) {
	t.Helper()

	var req *testAssertions
	if checkResp {
		req = requireNew(t)
	}

	asset := "lbtc"
	done := reportRequestError(t, params.swapType.String())

	switch params.swapType {
	case swap.SWAPTYPE_IN:
		maker, ok := params.makerNode.(*CLightningNodeWithLiquid)
		if !ok {
			t.Fatalf("maker node is not a CLightningNodeWithLiquid")
		}
		go func(node *CLightningNodeWithLiquid) {
			var response map[string]interface{}
			err := node.Rpc.Request(&clightning.SwapIn{
				SatAmt:              params.swapAmt,
				ShortChannelId:      params.scid,
				Asset:               asset,
				PremiumLimitRatePPM: params.premiumLimitRatePPM,
			}, &response)
			done <- err
			if req != nil {
				req.NoError(err)
			}
		}(maker)
	case swap.SWAPTYPE_OUT:
		taker, ok := params.takerNode.(*CLightningNodeWithLiquid)
		if !ok {
			t.Fatalf("taker node is not a CLightningNodeWithLiquid")
		}
		go func(node *CLightningNodeWithLiquid) {
			var response map[string]interface{}
			err := node.Rpc.Request(&clightning.SwapOut{
				SatAmt:              params.swapAmt,
				ShortChannelId:      params.scid,
				Asset:               asset,
				PremiumLimitRatePPM: params.premiumLimitRatePPM,
			}, &response)
			done <- err
			if req != nil {
				req.NoError(err)
			}
		}(taker)
	default:
		t.Fatalf("unknown swap type: %v", params.swapType)
	}
}

func Test_ClnCln_LWKElements_SwapIn(t *testing.T) {
	IsIntegrationTest(t)
	t.Parallel()

	cases := []struct {
		name      string
		claim     func(t *testing.T, params *testParams)
		filter    [2]string
		checkResp bool
	}{
		{
			name:  "claim_normal",
			claim: preimageClaimTest,
			filter: [2]string{
				os.Getenv("PEERSWAP_TEST_FILTER"),
				"",
			},
			checkResp: true,
		},
		{
			name:  "claim_coop",
			claim: coopClaimTest,
			filter: [2]string{
				os.Getenv("PEERSWAP_TEST_FILTER"),
				os.Getenv("PEERSWAP_TEST_FILTER"),
			},
			checkResp: false,
		},
		{
			name:  "claim_csv",
			claim: csvClaimTest,
			filter: [2]string{
				os.Getenv("PEERSWAP_TEST_FILTER"),
				os.Getenv("PEERSWAP_TEST_FILTER"),
			},
			checkResp: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bitcoind, liquidd, lightningds, scid, electrs, lwk := clnclnLWKLiquidSetup(t, uint64(math.Pow10(9)))
			DumpOnFailure(t,
				WithBitcoin(bitcoind),
				WithLiquid(liquidd),
				WithCLightningNodes(lightningds, []string{tc.filter[0], tc.filter[1]}),
				WithElectrs(electrs),
				WithLWK(lwk),
			)

			params := clnLiquidParams(t, liquidd, lightningds, scid, swap.SWAPTYPE_IN)

			startClnLwkSwap(t, params, tc.checkResp)

			tc.claim(t, params)
		})
	}
}

func Test_ClnCln_LWKLiquid_SwapOut(t *testing.T) {
	IsIntegrationTest(t)
	t.Parallel()

	cases := []struct {
		name      string
		claim     func(t *testing.T, params *testParams)
		setup     func(t *testing.T) (*testframework.BitcoinNode, *testframework.LiquidNode, []*CLightningNodeWithLiquid, string, *testframework.Electrs, *testframework.LWK)
		checkResp bool
	}{
		{
			name:  "claim_normal",
			claim: preimageClaimTest,
			setup: func(t *testing.T) (*testframework.BitcoinNode, *testframework.LiquidNode, []*CLightningNodeWithLiquid, string, *testframework.Electrs, *testframework.LWK) {
				t.Helper()
				return clnclnLWKLiquidSetup(t, uint64(math.Pow10(9)))
			},
			checkResp: true,
		},
		{
			name:  "claim_coop",
			claim: coopClaimTest,
			setup: func(t *testing.T) (*testframework.BitcoinNode, *testframework.LiquidNode, []*CLightningNodeWithLiquid, string, *testframework.Electrs, *testframework.LWK) {
				t.Helper()
				return clnclnLWKSetup(t, uint64(math.Pow10(9)))
			},
			checkResp: false,
		},
		{
			name:  "claim_csv",
			claim: csvClaimTest,
			setup: func(t *testing.T) (*testframework.BitcoinNode, *testframework.LiquidNode, []*CLightningNodeWithLiquid, string, *testframework.Electrs, *testframework.LWK) {
				t.Helper()
				return clnclnLWKSetup(t, uint64(math.Pow10(9)))
			},
			checkResp: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bitcoind, liquidd, lightningds, scid, electrs, lwk := tc.setup(t)
			DumpOnFailure(t,
				WithBitcoin(bitcoind),
				WithLiquid(liquidd),
				WithCLightningNodes(lightningds, nil),
				WithElectrs(electrs),
				WithLWK(lwk),
			)

			params := clnLiquidParams(t, liquidd, lightningds, scid, swap.SWAPTYPE_OUT)

			startClnLwkSwap(t, params, tc.checkResp)

			tc.claim(t, params)
		})
	}
}

func Test_ClnCln_LWKLiquid_BackendDown(t *testing.T) {
	IsIntegrationTest(t)
	t.Parallel()

	cases := []struct {
		name    string
		kill    func(lwk *testframework.LWK, electrs *testframework.Electrs)
		request func(node *CLightningNodeWithLiquid, params *testParams) error
	}{
		{
			name: "lwkdown",
			kill: func(lwk *testframework.LWK, _ *testframework.Electrs) {
				lwk.Process.Kill()
			},
			request: func(node *CLightningNodeWithLiquid, params *testParams) error {
				var response map[string]interface{}
				return node.Rpc.Request(
					&clightning.SwapOut{
						SatAmt:              params.swapAmt,
						ShortChannelId:      params.scid,
						Asset:               "lbtc",
						PremiumLimitRatePPM: params.premiumLimitRatePPM,
					},
					&response,
				)
			},
		},
		{
			name: "electrsdown",
			kill: func(_ *testframework.LWK, electrs *testframework.Electrs) {
				electrs.Process.Kill()
			},
			request: func(node *CLightningNodeWithLiquid, params *testParams) error {
				var response map[string]interface{}
				return node.Rpc.Request(
					&clightning.SwapOut{
						SatAmt:         params.swapAmt,
						ShortChannelId: params.scid,
						Asset:          "lbtc",
					},
					&response,
				)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require := requireNew(t)

			bitcoind, liquidd, lightningds, scid, electrs, lwk := clnclnLWKLiquidSetup(t, uint64(math.Pow10(9)))
			DumpOnFailure(t,
				WithBitcoin(bitcoind),
				WithLiquid(liquidd),
				WithCLightningNodes(lightningds, nil),
				WithElectrs(electrs),
				WithLWK(lwk),
			)

			params := clnLiquidParams(t, liquidd, lightningds, scid, swap.SWAPTYPE_OUT)

			tc.kill(lwk, electrs)

			err := tc.request(lightningds[1], params)
			require.Error(err)
		})
	}
}

// Failure dumps are handled via DumpOnFailure in failuredump.go

func buildLndLwkParams(
	t *testing.T,
	liquidd *testframework.LiquidNode,
	lightningds []*LndNodeWithLiquid,
	peerswapds []*PeerSwapd,
	scid string,
	swapType swap.SwapType,
) *testParams {
	t.Helper()

	require := requireNew(t)

	require.NotEmpty(lightningds)
	require.GreaterOrEqual(len(lightningds), 2)
	require.Len(peerswapds, len(lightningds))

	var (
		channelBalances []uint64
		walletBalances  []uint64
	)

	for _, lightningd := range lightningds {
		balance, err := lightningd.GetBtcBalanceSat()
		require.NoError(err)
		walletBalances = append(walletBalances, balance)

		balance, err = lightningd.GetChannelBalanceSat(scid)
		require.NoError(err)
		channelBalances = append(channelBalances, balance)
	}

	params := &testParams{
		swapAmt:             channelBalances[0] / 2,
		scid:                scid,
		origTakerWallet:     walletBalances[0],
		origMakerWallet:     walletBalances[1],
		origTakerBalance:    channelBalances[0],
		origMakerBalance:    channelBalances[1],
		takerNode:           lightningds[0],
		makerNode:           lightningds[1],
		takerPeerswap:       peerswapds[0].DaemonProcess,
		makerPeerswap:       peerswapds[1].DaemonProcess,
		chainRPC:            liquidd.RpcProxy,
		chaind:              liquidd,
		confirms:            LiquidConfirms,
		csv:                 LiquidCsv,
		swapType:            swapType,
		premiumLimitRatePPM: 100000,
		swapInPremiumRate:   premium.DefaultLBTCSwapInPremiumRatePPM,
		swapOutPremiumRate:  premium.DefaultLBTCSwapOutPremiumRatePPM,
	}

	return params
}

func mustLndNode(t *testing.T, node testframework.LightningNode) *LndNodeWithLiquid {
	t.Helper()

	lnd, ok := node.(*LndNodeWithLiquid)
	if !ok {
		t.Fatalf("unexpected lightning node type %T", node)
	}

	return lnd
}

func lndChanIDFromScid(t *testing.T, node *LndNodeWithLiquid, scid string) uint64 {
	t.Helper()

	lcid, err := node.ChanIdFromScid(scid)
	requireNoError(t, err)

	return lcid
}

func startLndLwkSwap(
	t *testing.T,
	requestType swap.SwapType,
	params *testParams,
	channelID uint64,
	requester *PeerSwapd,
	checkResp bool,
) {
	t.Helper()

	if requester == nil {
		t.Fatalf("nil peerswapd requester")
	}

	var req *testAssertions
	if checkResp {
		req = requireNew(t)
	}

	asset := "lbtc"

	done := reportRequestError(t, requestType.String())

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	var call func(context.Context) error

	switch requestType {
	case swap.SWAPTYPE_IN:
		call = func(ctx context.Context) error {
			_, err := requester.PeerswapClient.SwapIn(ctx, &peerswaprpc.SwapInRequest{
				ChannelId:           channelID,
				SwapAmount:          params.swapAmt,
				Asset:               asset,
				PremiumLimitRatePpm: params.premiumLimitRatePPM,
			})
			return err
		}
	case swap.SWAPTYPE_OUT:
		call = func(ctx context.Context) error {
			_, err := requester.PeerswapClient.SwapOut(ctx, &peerswaprpc.SwapOutRequest{
				ChannelId:           channelID,
				SwapAmount:          params.swapAmt,
				Asset:               asset,
				PremiumLimitRatePpm: params.premiumLimitRatePPM,
			})
			return err
		}
	default:
		t.Fatalf("unknown swap request type: %v", requestType)
	}

	go func() {
		err := call(ctx)
		done <- err
		if req != nil {
			req.NoError(err)
		}
	}()
}
