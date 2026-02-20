//go:build client
// +build client

package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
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
	// lld := len(data)
	// if MAX_MSG_LEN < len(data) {
	// 	return fmt.Errorf("message too long")
	// }

	var lenBuf [4]byte
	binary.LittleEndian.PutUint32(lenBuf[:], uint32(len(data)))

	writeAll(fd, lenBuf[:])
	return writeAll(fd, data)

	// wbuf := make([]byte, 4+lld)
	// binary.LittleEndian.PutUint32(wbuf[:4], uint32(lld))
	// copy(wbuf[4:], data)
	// println("calladoooo")
	// return writeAll(fd, wbuf)
}

func ReadResponse(fd int) error {
	var rbuf [4]byte
	if err := readFull(fd, rbuf[:]); err != nil {

		if _, ok := err.(syscall.Errno); ok {
			msg("read() error")
		} else if errors.Is(err, io.EOF) {
			msg("EOF")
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

	fmt.Printf("len:%d data:%.*s\n", msgLen, 100, payload)

	return nil
}

func main() {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_STREAM, 0)

	if err != nil {
		die(err, "socket()")
	}

	sockAddr := unix.SockaddrInet4{Port: 7116}
	copy(sockAddr.Addr[:], []byte{127, 0, 0, 1})

	if err = unix.Connect(fd, &sockAddr); err != nil {
		die(err, "connect()")
	}

	queryList := []string{"hello1", "hello2", "hello3", string(bytes.Repeat([]byte{'z'}, MAX_MSG_LEN)), "hello6x", string(bytes.Repeat([]byte{'z'}, MAX_MSG_LEN+400)), "hello5"}

	for _, s := range queryList {
		if err := sendReq(fd, []byte(s)); err != nil {
			unix.Close(fd)
			return
		}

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

func writeAll(fd int, buf []byte) error {
	for len(buf) > 0 {
		n, err := unix.Write(fd, buf)
		// unix.Sendto(fd, buf, unix.MSG_NOSIGNAL, nil)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.EOF
		}
		buf = buf[n:]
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
	}
	return nil
}
