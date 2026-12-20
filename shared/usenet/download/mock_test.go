package download

import (
	"bufio"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

type mockNNTPServer struct {
	listener net.Listener
	done     chan struct{}
	mu       sync.Mutex
	commands []string
}

func newMockNNTPServer(t *testing.T) *mockNNTPServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &mockNNTPServer{listener: ln, done: make(chan struct{})}
	go s.serve()
	return s
}

func (s *mockNNTPServer) serve() {
	defer close(s.done)
	conn, err := s.listener.Accept()
	if err != nil {
		return
	}
	defer conn.Close()
	fmt.Fprint(conn, "200 mock nntp ready\r\n")
	scanner := bufio.NewScanner(conn)
	for scanner.Scan() {
		command := scanner.Text()
		s.mu.Lock()
		s.commands = append(s.commands, command)
		s.mu.Unlock()
		switch {
		case strings.HasPrefix(command, "AUTHINFO USER "):
			fmt.Fprint(conn, "381 password required\r\n")
		case strings.HasPrefix(command, "AUTHINFO PASS "):
			fmt.Fprint(conn, "281 authentication accepted\r\n")
		case command == "DATE":
			fmt.Fprint(conn, "111 20260830010101\r\n")
		case command == "GROUP alt.test":
			fmt.Fprint(conn, "211 1 1 1 alt.test\r\n")
		case command == "BODY <part-1>":
			fmt.Fprint(conn, "222 1 <part-1> body follows\r\n=ybegin line=128 size=4 name=x.bin\r\nklmn\r\n=yend size=4\r\n.\r\n")
		case command == "BODY <part-slow>":
			fmt.Fprint(conn, "222 1 <part-slow> body follows\r\n=ybegin line=128 size=4 name=x.bin\r\n")
			time.Sleep(60 * time.Millisecond)
			fmt.Fprint(conn, "klmn\r\n")
			return
		case command == "BODY <part-hang>":
			fmt.Fprint(conn, "222 1 <part-hang> body follows\r\n=ybegin line=128 size=4 name=x.bin\r\n")
			conn.Read(make([]byte, 1)) // stall until the client's read deadline closes the conn
			return
		case command == "QUIT":
			fmt.Fprint(conn, "205 closing connection\r\n")
			return
		default:
			fmt.Fprint(conn, "500 unexpected command\r\n")
		}
	}
}

func (s *mockNNTPServer) close(t *testing.T) {
	t.Helper()
	s.listener.Close()
	select {
	case <-s.done:
	case <-time.After(time.Second):
		t.Fatal("mock NNTP server did not stop")
	}
}

func (s *mockNNTPServer) addr() (string, int) {
	host, port, _ := net.SplitHostPort(s.listener.Addr().String())
	var n int
	fmt.Sscanf(port, "%d", &n)
	return host, n
}

func (s *mockNNTPServer) commandLog() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.commands, "\n")
}
