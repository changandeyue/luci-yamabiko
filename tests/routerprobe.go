// In-namespace echo test for the packaged client's SOCKS5 TCP and UDP paths.
package main

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"os"
	"time"
)

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

var target = []byte{1, 10, 9, 0, 1, 0x4e, 0x20} // server's TUN IP, port 20000
var payload = []byte("tsubasa-test-echo")

func connect(cmd byte, dst []byte) (net.Conn, string) {
	c, err := net.DialTimeout("tcp4", "127.0.0.1:10808", time.Second)
	check(err)
	c.SetDeadline(time.Now().Add(8 * time.Second))
	_, err = c.Write([]byte{5, 1, 0})
	check(err)
	var b [10]byte
	_, err = io.ReadFull(c, b[:2])
	check(err)
	if b[0] != 5 || b[1] != 0 {
		check(fmt.Errorf("SOCKS greeting refused"))
	}
	_, err = c.Write(append([]byte{5, cmd, 0}, dst...))
	check(err)
	_, err = io.ReadFull(c, b[:])
	check(err)
	if b[0] != 5 || b[1] != 0 || b[3] != 1 {
		check(fmt.Errorf("SOCKS reply: %v", b))
	}
	return c, fmt.Sprintf("127.0.0.1:%d", int(b[8])*256+int(b[9]))
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "occupy" {
		listener, err := net.Listen("tcp4", "127.0.0.1:10809")
		check(err)
		defer listener.Close()
		time.Sleep(20 * time.Second)
		return
	}
	const addr = "10.9.0.1:20000"
	ln, err := net.Listen("tcp4", addr)
	check(err)
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		check(err)
		defer c.Close()
		if c.RemoteAddr().(*net.TCPAddr).IP.String() != "10.9.0.2" {
			check(fmt.Errorf("TCP did not traverse the tunnel"))
		}
		fmt.Println("TCP echo peer:", c.RemoteAddr())
		_, err = io.CopyN(c, c, int64(len(payload)))
		check(err)
	}()
	tcp, _ := connect(1, target)
	defer tcp.Close()
	_, err = tcp.Write(payload)
	check(err)
	buf := make([]byte, 256)
	_, err = io.ReadFull(tcp, buf[:len(payload)])
	check(err)
	if !bytes.Equal(payload, buf[:len(payload)]) {
		check(fmt.Errorf("TCP echo mismatch"))
	}
	fmt.Println("SOCKS5 CONNECT passed")
	server, err := net.ListenPacket("udp4", addr)
	check(err)
	defer server.Close()
	go func() {
		var data [256]byte
		n, peer, err := server.ReadFrom(data[:])
		check(err)
		if peer.(*net.UDPAddr).IP.String() != "10.9.0.2" {
			check(fmt.Errorf("UDP did not traverse the tunnel"))
		}
		fmt.Println("UDP echo peer:", peer)
		_, err = server.WriteTo(data[:n], peer)
		check(err)
	}()
	control, relay := connect(3, []byte{1, 0, 0, 0, 0, 0, 0})
	defer control.Close()
	udp, err := net.Dial("udp4", relay)
	check(err)
	defer udp.Close()
	udp.SetDeadline(time.Now().Add(8 * time.Second))
	packet := append(append([]byte{0, 0, 0}, target...), payload...)
	_, err = udp.Write(packet)
	check(err)
	n, err := udp.Read(buf)
	check(err)
	if !bytes.Equal(packet, buf[:n]) {
		check(fmt.Errorf("UDP echo mismatch"))
	}
	fmt.Println("SOCKS5 UDP ASSOCIATE passed")
}
