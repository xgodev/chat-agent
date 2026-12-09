package peer

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const header = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"

// tables makes the kernel's tables of a test: tcp and tcp6, in that order.
func tables(t *testing.T, tcp, tcp6 string) {
	t.Helper()
	dir := t.TempDir()
	four, six := filepath.Join(dir, "tcp"), filepath.Join(dir, "tcp6")
	require.NoError(t, os.WriteFile(four, []byte(header+tcp), 0o600))
	require.NoError(t, os.WriteFile(six, []byte(header+tcp6), 0o600))
	saved := Tables
	Tables = []string{filepath.Join(dir, "absent"), four, six}
	t.Cleanup(func() { Tables = saved })
}

func line(local, remote, uid string) string {
	return "   0: " + local + " " + remote + " 01 00000000:00000000 00:00000000 00000000  " + uid + "        0 12345 1 0 20 4 30 10 -1\n"
}

func TestUID(t *testing.T) {
	tables(t,
		"short line\n"+
			line("zz:1F99", "0100007F:D431", "7")+
			line("0100007F:D431", "0100007F:1F99", "notanumber")+
			line("0100007F:1F99", "0100007F:D431", "1000")+
			line("0100007F:D431", "0100007F:1F98", "1005")+
			line("0100007F:D431", "0100007F:1F99", "1002"),
		line("0000000000000000FFFF00000100007F:D432", "0000000000000000FFFF00000100007F:1F90", "1003")+
			line("00000000000000000000000001000000:D433", "00000000000000000000000001000000:1F90", "1004"))
	assert.Equal(t, 1002, UID("127.0.0.1:54321", "127.0.0.1:8089"), "the client's end, to the bot's port")
	assert.Equal(t, 1005, UID("127.0.0.1:54321", ""), "no local address: the first client end")
	assert.Equal(t, 1003, UID("127.0.0.1:54322", "[::ffff:127.0.0.1]:8080"), "IPv4 written as IPv6")
	assert.Equal(t, 1004, UID("[::1]:54323", "[::1]:8080"))
	assert.Equal(t, Unknown, UID("127.0.0.1:1", "127.0.0.1:8089"), "no such connection")
	assert.Equal(t, Unknown, UID("not an address", ""))
}

func TestParse(t *testing.T) {
	for _, field := range []string{"0100007F", "0100007F:zz", "0100:1F99", "zz:1F99"} {
		_, ok := parse(field)
		assert.False(t, ok, field)
	}
}

func TestOf(t *testing.T) {
	tables(t, line("0100007F:D431", "0100007F:1F99", "1002"), "")
	r, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)
	r.RemoteAddr = "127.0.0.1:54321"
	assert.Equal(t, 1002, Of(r), "no local address in the context")
	local := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8089}
	r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, local))
	assert.Equal(t, 1002, Of(r))
	local.Port = 8080
	assert.Equal(t, Unknown, Of(r))
}

// TestKernel reads the kernel's own tables: on Linux, a connection of this process is its uid.
func TestKernel(t *testing.T) {
	if _, err := os.Stat(Tables[0]); err != nil {
		t.Skip("no /proc/net/tcp: not Linux")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = listener.Close() }()
	client, err := net.Dial("tcp", listener.Addr().String())
	require.NoError(t, err)
	defer func() { _ = client.Close() }()
	server, err := listener.Accept()
	require.NoError(t, err)
	defer func() { _ = server.Close() }()
	assert.Equal(t, os.Getuid(), UID(server.RemoteAddr().String(), server.LocalAddr().String()))
}
