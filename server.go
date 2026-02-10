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

const MAX_MSG_LEN = 32 << 20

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

	if msgLen > MAX_MSG_LEN {
		msg("Too Long!")
		conn.wantClose = true
		return false // want close
	}

	if uint32(len(conn.in)) < 4+msgLen {
		return false // not enough bytes yet
	}

	// full message is available
	payload := conn.in[4 : 4+msgLen]
	fmt.Printf("client says: len:%d data:%.*s\n",
		msgLen, 100, payload)

	// echo back
	out := make([]byte, 4+msgLen)
	binary.BigEndian.PutUint32(out[:4], msgLen)
	copy(out[4:], payload)

	conn.out = append(conn.out, out...)

	// remove processed message from incoming buffer
	conn.in = conn.in[4+msgLen:]

	return true
}

// handleRead handles reading from a file descriptor in a low-level event loop.
func handleRead(conn *Conn) {
	buf := make([]byte, 64*1024)

	// 1. Allocate a buffer for reading
	//    - Use a fixed-size byte slice, e.g., 64KB, to minimize syscalls.
	//    - This buffer is only temporary; append the read bytes to conn.incoming.

	rv, err := unix.Read(conn.fd, buf)
	if err != nil {
		if errno, ok := errnoFromErr(err); ok {
			if rv < 0 && (errno == unix.EAGAIN || errno == unix.EWOULDBLOCK) {
				return
			}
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
		return
	} else {
		conn.wantRead = true
	}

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

		for i := range pollArgs[1:] {
			ready := pollArgs[i].Revents
			if ready == 0 {
				continue
			}
			connec := fdToConn[pollArgs[i].Fd]
			if ready > 0&unix.POLLIN {
				if !connec.wantRead {
					panic("conn should want read?")
				}
				handleRead(connec)
			}
			if ready > 0&unix.POLLOUT {
				if !connec.wantWrite {
					panic("conn should want write?")
				}
				handleWrite(connec)
			}
			if (ready > 0&unix.POLLERR) || connec.wantClose {
				unix.Close(connec.fd)
				fdToConn[connec.fd] = nil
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
