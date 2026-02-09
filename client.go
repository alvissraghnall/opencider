//go:build client
// +build client

package main

import (
	"encoding/binary"
	"fmt"
	"io"
	"log"
	"net"
)

func main() {
	conn, err := net.Dial("tcp", "localhost:7116")
	if err != nil {
		fmt.Println("Error connecting:", err)
		return
	}
	defer conn.Close()

	// // Send a message to the server
	// _, err = conn.Write([]byte("Hello, server!"))
	// if err != nil {
	// 	fmt.Println("Error sending message:", err)
	// 	return
	// }

	// // Receive the server's response
	// buffer := make([]byte, 1024)
	// n, err := conn.Read(buffer)
	// if err != nil {
	// 	if err.Error() != "EOF" {
	// 		log.Println("Error reading response:", err)
	// 	}
	// } else {
	// 	fmt.Printf("Received from server: %s\n", string(buffer[:n]))
	// }

	for _, q := range []string{"hello1", "hello2", "hello3"} {
		if err := query(conn, []byte(q)); err != nil {
			log.Println(err)
			return
		}
	}

	return
}

const K_MAX_MSG uint32 = 1 << 12

func query(conn net.Conn, text []byte) error {

	var len uint32 = uint32(len(text))

	if len > K_MAX_MSG {
		return fmt.Errorf("message too large: %d", len)
	}

	if err := writeMessage(conn, text); err != nil {
		return err
	}
	// Read 4-byte length prefix
	var lenBuf [4]byte
	if err := readFull(conn, lenBuf[:]); err != nil {
		return err
	}

	msgLen := binary.LittleEndian.Uint32(lenBuf[:])

	if msgLen > uint32(K_MAX_MSG) {
		return fmt.Errorf("message too large: %d", msgLen)
	}

	msg := make([]byte, msgLen)
	if err := readFull(conn, msg); err != nil {
		return err
	}

	fmt.Printf("server says: %.*s\n", msgLen, msg)

	return nil
}

func writeMessage(conn net.Conn, msg []byte) error {
	var lenBuf [4]byte
	binary.LittleEndian.PutUint32(lenBuf[:], uint32(len(msg)))

	if _, err := conn.Write(lenBuf[:]); err != nil {
		return err
	}
	if _, err := conn.Write(msg); err != nil {
		return err
	}
	return nil
}

func readFull(conn net.Conn, buf []byte) error {
	_, err := io.ReadFull(conn, buf)
	return err
}
