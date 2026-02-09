//go:build server
// +build server

package main

import (
	"encoding/binary"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

type Conn struct {
	fd int

	wantRead  bool
	wantWrite bool
	wantClose bool

	in  []byte
	out []byte
}

func readFull(conn net.Conn, buf []byte) error {
	_, err := io.ReadFull(conn, buf)
	return err
}

const K_MAX_MSG uint = 1 << 12

func oneRequest(conn net.Conn) ([]byte, error) {
	// Read 4-byte length prefix
	var lenBuf [4]byte
	if err := readFull(conn, lenBuf[:]); err != nil {
		return nil, err
	}

	msgLen := binary.LittleEndian.Uint32(lenBuf[:])

	if msgLen > uint32(K_MAX_MSG) {
		return nil, fmt.Errorf("message too large: %d", msgLen)
	}

	msg := make([]byte, msgLen)
	if err := readFull(conn, msg); err != nil {
		return nil, err
	}

	fmt.Printf("client says: %.*s\n", msgLen, msg)

	var reply []byte = []byte("world")

	if err := writeMessage(conn, reply); err != nil {
		return nil, err
	}

	return msg, nil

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

func msg(msg []byte) {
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

		// if pollArgs[0].Revents {
		// if
		// }

		// if (poll_args[0].revents) {
		//           if (Conn *conn = handle_accept(fd)) {
		//               // put it into the map
		//               if (fd2conn.size() <= (size_t)conn->fd) {
		//                   fd2conn.resize(conn->fd + 1);
		//               }
		//               assert(!fd2conn[conn->fd]);
		//               fd2conn[conn->fd] = conn;
		//           }
		//       }

	}

	// Listen on port 7116
	listen, err := net.Listen("tcp", "localhost:7116")
	if err != nil {
		log.Fatal("Error starting server:", err)
	}
	defer listen.Close()

	fmt.Println("Server is listening on port 7116...")

	for {
		// Accept new client connections
		conn, err := listen.Accept()
		if err != nil {
			log.Println("Error accepting connection:", err)
			continue
		}

		// Handle client requests in a separate goroutine
		go handleConnection(conn)
	}
}

func handleConnection(conn net.Conn) {
	// Close the connection after sending the response
	defer conn.Close()
	// Read the message from the client
	// buffer := make([]byte, 1024)
	// n, err := conn.Read(buffer)
	// if err != nil {
	// 	log.Println("Error reading from client:", err)
	// 	conn.Close()
	// 	return
	// }

	// // Print the message from the client
	// fmt.Printf("Received from client: %s\n", string(buffer[:n]))

	// // Send a response to the client
	// _, err = conn.Write([]byte("Hello, client!"))
	// if err != nil {
	// 	log.Println("Error sending response to client:", err)
	// }

	for {
		_, err := oneRequest(conn)
		if err != nil {
			break
		}

	}

}
