//go:build client
// +build client

package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

const MAX_MSG_LEN = 32 << 20

func msg(msg string) {
	fmt.Fprintf(os.Stderr, "%s\n", msg)
}

func msgErrno(msg string, err error) {
	if err == nil {
		return
	}

	if errno, ok := err.(syscall.Errno); ok {
		fmt.Fprintf(os.Stderr, "[errno:%d] %s\n", int(errno), msg)
	} else {
		fmt.Fprintf(os.Stderr, "[error] %s: %v\n", msg, err)
	}
}

func die(errno error, msg string) {
	// fmt.Fprintf(os.Stderr, "[%d] %s\n", errno, msg)
	msgErrno(msg, errno)
	os.Exit(1)
}

func sendReq(fd int, data []byte) error {
	lld := len(data)
	if MAX_MSG_LEN < len(data) {
		return fmt.Errorf("message too long")
	}

	wbuf := make([]byte, 4+lld)
	binary.BigEndian.PutUint32(wbuf[:4], uint32(lld))
	copy(wbuf[4:], data)
	println("calladoooo")
	return writeAll(fd, wbuf)
}

func ReadResponse(fd int) error {
	var rbuf [4]byte
	if err := readFull(fd, rbuf[:]); err != nil {

		if errno, ok := err.(syscall.Errno); ok {
			if errno == 0 {
				msg("EOF")
			} else {
				msg("read() error")
			}
		}
		return err
	}

	msgLen := binary.LittleEndian.Uint32(rbuf[:4])

	if msgLen > MAX_MSG_LEN {
		msg("Too Long!")
		return fmt.Errorf("Message too long.")
	}

	payload := make([]byte, msgLen)
	if err := readFull(fd, payload); err != nil {
		msg("read() error")
		return err
	}

	fmt.Printf("len:%u data:%.*s\n", msgLen, 100, payload)

	return nil
}

func main() {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_STREAM, 0)

	if err != nil {
		die(err, "socket()")
	}

	sockAddr := unix.SockaddrInet4{Port: 7116}
	copy(sockAddr.Addr[:], []byte{0, 0, 0, 0})

	if err = unix.Connect(fd, &sockAddr); err != nil {
		die(err, "connect()")
	}

	queryList := []string{"hello1", "hello2", "hello3", string(bytes.Repeat([]byte{'z'}, MAX_MSG_LEN)), string(bytes.Repeat([]byte{'z'}, MAX_MSG_LEN+400)), "hello5"}

	for _, s := range queryList {
		if err := sendReq(fd, []byte(s)); err != nil {
			unix.Close(fd)
			return
		}
		println(s)
	}

	for range queryList {
		if err := ReadResponse(fd); err != nil {
			unix.Close(fd)
			return
		}
	}

	// for _, q := range []string{"hello1", "hello2", "hello3"} {
	// 	if err := query(conn, []byte(q)); err != nil {
	// 		log.Println(err)
	// 		return
	// 	}
	// }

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

	msgLen := binary.LittleEndian.Uint32(lenBuf[:])

	if msgLen > uint32(K_MAX_MSG) {
		return fmt.Errorf("message too large: %d", msgLen)
	}

	msg := make([]byte, msgLen)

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

func writeAll(fd int, buf []byte) error {
	for len(buf) > 0 {
		n, err := unix.Write(fd, buf)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.EOF
		}
		buf = buf[n:]
		println(buf)
	}
	return nil
}

func readFull(fd int, buf []byte) error {
	for len(buf) > 0 {
		n, err := unix.Read(fd, buf)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.EOF
		}
		buf = buf[n:]
		println(buf)
	}
	return nil
}
