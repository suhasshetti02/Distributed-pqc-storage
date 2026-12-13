package p2p

import "net"

// Peer is an interface that represents the remote node
type Peer interface {
	net.Conn
	Send([]byte) error
	SendFrame(byte, []byte) error
	CloseStream()
	RemoteNodeID() string
	PauseDecoder(bool)
}

// Transport is anything that handles the communication
// between the nodes in he network. This can be of the
// form (TCP, UDP, websockets, ...)

type Transport interface {
	Addr() string
	Dial(string) error
	ListenAndAccept() error
	Consume() <-chan RPC
	Close() error
}
