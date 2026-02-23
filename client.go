//go:build client
// +build client

package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

const MAX_MSG_LEN = 1 << 12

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

func sendReq(fd int, cmd []string) error {
	var totalLen uint32 = 4 // for argc

	for _, s := range cmd {
		totalLen += 4 + uint32(len(s))
	}

	if totalLen > MAX_MSG_LEN {
		return fmt.Errorf("message too long")
	}

	buf := make([]byte, 4+totalLen)

	// total length
	binary.LittleEndian.PutUint32(buf[0:4], totalLen)

	// argc
	binary.LittleEndian.PutUint32(buf[4:8], uint32(len(cmd)))

	cur := 8
	for _, s := range cmd {
		binary.LittleEndian.PutUint32(buf[cur:cur+4], uint32(len(s)))
		cur += 4

		copy(buf[cur:cur+len(s)], s)
		cur += len(s)
	}

	return writeAll(fd, buf)
}

func ReadResponse(fd int) error {
	var hdr [4]byte
	if err := readFull(fd, hdr[:]); err != nil {
		if errors.Is(err, io.EOF) {
			msg("EOF")
		} else {
			msg("read() error")
		}
		return err
	}

	msgLen := binary.LittleEndian.Uint32(hdr[:])

	if msgLen > MAX_MSG_LEN {
		msg("too long")
		return fmt.Errorf("message too long")
	}

	payload := make([]byte, msgLen)
	if err := readFull(fd, payload); err != nil {
		println("RRRR")
		msg("read() error")
		return err
	}

	if msgLen < 4 {
		msg("bad response")
		return fmt.Errorf("bad response")
	}

	rescode := binary.LittleEndian.Uint32(payload[:4])
	message := payload[4:]

	fmt.Printf("server says: [%d] %s\n", rescode, string(message))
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

	// queryList := []string{"hello1", "hello2", "hello3", string(bytes.Repeat([]byte{'z'}, MAX_MSG_LEN)), "hello6x", string(bytes.Repeat([]byte{'z'}, MAX_MSG_LEN+400)), "hello5"}

	cmd := os.Args[1:]
	if len(cmd) == 0 {
		fmt.Println("usage: client arg1 arg2 ...")
		return
	}

	if err := sendReq(fd, cmd); err != nil {
		unix.Close(fd)
		return
	}

	if err := ReadResponse(fd); err != nil {
		unix.Close(fd)
		return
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
