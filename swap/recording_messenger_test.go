package swap

// testBitcoinNetwork is the chain name the request messages in these tests
// carry.
const testBitcoinNetwork = "mainnet"

// lastMessageMessenger keeps the last message that was sent.
type lastMessageMessenger struct {
	peer    string
	kind    int
	payload []byte
}

func (m *lastMessageMessenger) AddMessageHandler(func(string, string, []byte) error) {}
func (m *lastMessageMessenger) SendMessage(peer string, payload []byte, kind int) error {
	m.peer, m.payload, m.kind = peer, payload, kind
	return nil
}
