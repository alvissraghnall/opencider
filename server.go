//go:build server
// +build server

package main

import (
	"encoding/binary"
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

const (
	MAX_STR_COUNT = 1 << 10
	MAX_STR_LEN   = 1 << 12
)

type Conn struct {
	fd int

	wantRead  bool
	wantWrite bool
	wantClose bool

	in  []byte
	out []byte
}

func createListener(port int) (int, error) {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_STREAM, 0)
	if err != nil {
		return -1, err
	}
	unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_REUSEADDR, 1)
	unix.SetNonblock(fd, true)

	addr := &unix.SockaddrInet4{Port: port}
	copy(addr.Addr[:], []byte{0, 0, 0, 0})

	if err := unix.Bind(fd, addr); err != nil {
		return -1, err
	}

	if err := unix.Listen(fd, unix.SOMAXCONN); err != nil {
		return -1, err
	}

	return fd, nil
}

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

func errnoFromErr(err error) (syscall.Errno, bool) {
	if err == nil {
		return 0, false
	}

	errno, ok := err.(syscall.Errno)
	return errno, ok
}

func acceptClient(fd int) *Conn {
	for {
		connFd, sa, err := unix.Accept(fd)
		if err != nil {
			if err == unix.EAGAIN {
				return nil
			}
			msgErrno("accept() error", err)
			return nil
		}

		switch addr := sa.(type) {
		case *unix.SockaddrInet4:
			ip := addr.Addr
			fmt.Fprintf(os.Stderr, "new client from %d.%d.%d.%d:%d\n",
				ip[0], ip[1], ip[2], ip[3],
				addr.Port,
			)
		case *unix.SockaddrInet6:
			ip := addr.Addr
			fmt.Fprintf(os.Stderr, "new client from [%x:%x:%x:%x:%x:%x:%x:%x]:%d\n",
				ip[0]<<8|ip[1], ip[2]<<8|ip[3], ip[4]<<8|ip[5], ip[6]<<8|ip[7],
				ip[8]<<8|ip[9], ip[10]<<8|ip[11], ip[12]<<8|ip[13], ip[14]<<8|ip[15],
				addr.Port,
			)
		default:
			fmt.Fprintf(os.Stderr, "unknown address type\n")
		}

		unix.SetNonblock(connFd, true)

		c := &Conn{
			fd:       connFd,
			wantRead: true,
		}
		return c
	}
}

// process 1 request if there is enough data
func tryOneRequest(conn *Conn) bool {
	if len(conn.in) < 4 {
		return false // need more bytes
	}
	msgLen := binary.LittleEndian.Uint32(conn.in[:4])

	if msgLen > MAX_STR_LEN {
		msg(fmt.Sprintf("Message length: %d Too Long. Need < %d\n", msgLen, MAX_STR_LEN))
		conn.wantClose = true
		return false // want close
	}

	if uint32(len(conn.in)) < 4+msgLen {
		return false // not enough bytes yet
	}

	// full message is available
	// payload := conn.in[4 : 4+msgLen]
	// fmt.Printf("client says: len:%d data:%.*s\n",
	// 	msgLen, 100, payload)

	// // echo back
	// out := make([]byte, 4+msgLen)
	// binary.LittleEndian.PutUint32(out[:4], msgLen)
	// copy(out[4:], payload)

	// conn.out = append(conn.out, out...)
	//
	var request []byte = conn.in[4 : 4+msgLen]
	cmd, success := parseReq(request)
	if !success {
		msg("Bad Request!")
		conn.wantClose = true
		return false
	}

	resp := Response{}
	doRequest(cmd, &resp)
	conn.out = makeResponse(resp, conn.out)

	println(len(conn.in))
	// remove processed message from incoming buffer
	conn.in = conn.in[4+msgLen:]

	println(len(conn.in))

	return true
}

func handleRead(conn *Conn) {
	buf := make([]byte, 64*1024)

	// 1. Allocate a buffer for reading
	rv, err := unix.Read(conn.fd, buf)
	if err != nil {
		if errno, ok := errnoFromErr(err); ok {
			if rv < 0 && (errno == unix.EAGAIN || errno == unix.EWOULDBLOCK) {
				return
			}
			println("$$$")
			msgErrno("read() error", err)
			conn.wantClose = true
			return
		}
	}

	if rv == 0 {
		if len(conn.in) == 0 {
			msg("client closed connection normally")
		} else {
			msg("Unexpected EOF")
		}
		conn.wantClose = true
		return
	}

	conn.in = append(conn.in, buf[:rv]...)

	for tryOneRequest(conn) {
	}

	if len(conn.out) > 0 {
		conn.wantRead = false
		conn.wantWrite = true
		handleWrite(conn)
	} else {
		conn.wantRead = true
	}
	return

}

func handleWrite(conn *Conn) {
	// we should only be here if there is data queued to send.
	// If outgoing is empty, the event loop logic is broken.
	if len(conn.out) <= 0 {
		panic("Event loop logic broken!")
	}

	rv, err := unix.Write(conn.fd, conn.out)
	if err != nil {
		if errno, ok := errnoFromErr(err); ok {
			if rv < 0 && (errno == unix.EAGAIN || errno == unix.EWOULDBLOCK) {
				return //not ready yet
			}
			// If write failed for any other reason, mark the connection for closing and stop doing further work on this connection
			msgErrno("write() error", err)
			conn.wantClose = true
			return
		}
	}

	// Remove rv bytes (bytes succewssfully written) from the front of the outgoing buffer.
	conn.out = conn.out[rv:]

	// Update what events we want to listen for next.
	// If there's no more data to send:
	if len(conn.out) == 0 {
		conn.wantRead = true
		conn.wantWrite = false
	} else {
		// - Keep watching for write readiness
		conn.wantWrite = true
	}
}

func main() {

	fd, err := createListener(7116)
	if fd < 0 {
		die(err, "socket listening failed.")
	}

	var pollArgs []unix.PollFd
	var fdToConn []*Conn

	for {
		pollArgs = pollArgs[:0]
		var pfd unix.PollFd = unix.PollFd{
			Fd:      int32(fd),
			Events:  unix.POLLIN,
			Revents: 0,
		}
		pollArgs = append(pollArgs, pfd)

		for _, conn := range fdToConn {
			if conn == nil {
				continue
			}
			var pfd unix.PollFd = unix.PollFd{
				Fd:      int32(conn.fd),
				Events:  unix.POLLERR,
				Revents: 0,
			}
			if conn.wantRead {
				pfd.Events |= unix.POLLIN
			}
			if conn.wantWrite {
				pfd.Events |= unix.POLLOUT
			}
			pollArgs = append(pollArgs, pfd)

		}

		// wait 4 readiness
		rv, err := unix.Poll(pollArgs, -1)
		if err != nil {
			if errno, ok := errnoFromErr(err); ok {
				if rv < 0 && errno == unix.EINTR {
					continue
				}
				die(errno, "poll")
			} else {
				fmt.Println("Not a syscall error:", err)
			}
		}

		if pollArgs[0].Revents != 0 {
			if conn := acceptClient(fd); conn != nil {
				// if conn.fd >= len(fdToConn) {
				// 	fdToConn = append(fdToConn, make([]*Conn, conn.fd-len(fdToConn)+1)...)
				// }
				fdToConn = ensureSize(fdToConn, conn.fd)
				if fdToConn[conn.fd] != nil {
					panic("fdToConn[conn.fd] already has value!")
				}
				fdToConn[conn.fd] = conn
			}
		}

		for _, pfd := range pollArgs[1:] {
			ready := pfd.Revents
			if ready == 0 {
				continue
			}

			connec := fdToConn[pfd.Fd]

			if ready&unix.POLLIN != 0 {
				if !connec.wantRead {
					panic("conn should want read?")
				}
				handleRead(connec)
			}

			if ready&unix.POLLOUT != 0 {
				if !connec.wantWrite {
					panic("conn should want write?")
				}
				handleWrite(connec)
			}

			if ready&unix.POLLERR != 0 || connec.wantClose {
				unix.Close(connec.fd)
				fdToConn[connec.fd] = nil
			}

			if ready&(unix.POLLHUP|unix.POLLERR) != 0 {
				connec.wantClose = true
			}
		}

	}
}

func ensureSize[T any](s []T, n int) []T {
	if n >= len(s) {
		s = append(s, make([]T, n-len(s)+1)...)
	}
	return s
}

func parseReq(data []byte) ([]string, bool) {
	var out []string

	// Step 1: read number of strings
	length, data, ok := readU32(data)
	println(length, len(data))
	if !ok {
		return nil, false
	}

	// Limit number of strings to prevent DoS
	if length > MAX_STR_COUNT {
		return nil, false
	}

	// Step 2: read each string
	for i := uint32(0); i < length; i++ {
		println("START ITER", i, "len(data) =", len(data))
		if len(data) < 4 {
			return nil, false
		}
		strLen := binary.LittleEndian.Uint32(data[:4])
		println(strLen)
		data = data[4:]

		println(len(data))
		// if !ok {
		// 	return nil, false
		// }
		if strLen > MAX_STR_LEN {
			return nil, false
		}

		var str string
		str, data, ok = readStr(data, int(strLen))
		if !ok {
			return nil, false
		}

		println(str, len(data), ok)

		out = append(out, str)
		println(i, length, i < length, len(data))
	}

	if len(data) != 0 {
		println(len(data))
		return nil, false
	}

	fmt.Println(out)
	return out, true
}

func readU32(cur []byte) (uint32, []byte, bool) {
	if len(cur) < 4 {
		return 0, cur, false
	}
	val := binary.LittleEndian.Uint32(cur[:4])
	return val, cur[4:], true
}

func readStr(cur []byte, n int) (string, []byte, bool) {
	if len(cur) < n {
		return "", cur, false
	}
	s := string(cur[:n])
	return s, cur[n:], true
}

type Response struct {
	status uint32
	data   []byte
}

// placeholder; implemented later
var gData = make(map[string]string)

func doRequest(cmd []string, out *Response) {
	if len(cmd) == 2 && cmd[0] == "get" {
		if value, ok := gData[cmd[1]]; ok {
			fmt.Println("Found key with value:", value)
			out.data = []byte(value)
		} else {
			out.status = ResNx // not found
			return
		}

	} else if len(cmd) == 3 && cmd[0] == "set" {
		// gData[cmd[1]], cmd[2] = cmd[2], gData[cmd[1]]
		gData[cmd[1]] = cmd[2]
	} else if len(cmd) == 2 && cmd[0] == "del" {
		delete(gData, cmd[1])
	} else {
		out.status = ResErr // unrecognized command
	}
}

func swapMaps[K comparable, V any](a, b map[K]V) (map[K]V, map[K]V) {
	a, b = b, a
	return a, b
}

const (
	ResOk  = 0
	ResErr = 1
	ResNx  = 2
)

func makeResponse(resp Response, out []byte) []byte {
	var responseLen uint32 = uint32(len(resp.data)) + 4
	val := make([]byte, 4+4+responseLen)

	binary.LittleEndian.PutUint32(val[:4], responseLen)
	binary.LittleEndian.PutUint32(val[4:4+4], resp.status)
	copy(val[4+4:], resp.data)
	out = append(out, val...)
	return out
}
