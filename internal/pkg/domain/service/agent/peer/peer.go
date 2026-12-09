// Package peer tells which user opened a local TCP connection to the bot. SO_PEERCRED exists
// only for Unix sockets, so it reads the kernel's socket tables (/proc/net/tcp and tcp6): the
// line whose local address is the request's remote address is the client's end, and names its
// owner.
package peer

import (
	"bufio"
	"encoding/hex"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
)

// Unknown is the uid of a connection whose owner was not found: it matches no question.
const Unknown = -1

// Tables are the kernel's TCP socket tables.
var Tables = []string{"/proc/net/tcp", "/proc/net/tcp6"}

// Of returns the uid that opened the connection of r, Unknown when it is not found.
func Of(r *http.Request) int {
	local := ""
	if addr, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
		local = addr.String()
	}
	return UID(r.RemoteAddr, local)
}

// UID returns the owner of the socket whose local address is remote and, when local is not
// empty, whose remote address is local: the client's end of a connection the bot accepted.
// Unknown when no table has it.
func UID(remote, local string) int {
	client, err := netip.ParseAddrPort(remote)
	if err != nil {
		return Unknown
	}
	client = unmap(client)
	server, err := netip.ParseAddrPort(local)
	bound := err == nil
	server = unmap(server)
	for _, table := range Tables {
		file, err := os.Open(table) //nolint:gosec // reason: the kernel's socket tables
		if err != nil {
			continue
		}
		uid := find(bufio.NewScanner(file), client, server, bound)
		_ = file.Close()
		if uid != Unknown {
			return uid
		}
	}
	return Unknown
}

// find returns the uid of the line of the client's end in a table, Unknown when none.
func find(lines *bufio.Scanner, client, server netip.AddrPort, bound bool) int {
	for lines.Scan() {
		fields := strings.Fields(lines.Text())
		if len(fields) < 8 {
			continue
		}
		local, ok := parse(fields[1])
		if !ok || local != client {
			continue
		}
		if far, ok := parse(fields[2]); bound && (!ok || far != server) {
			continue
		}
		if uid, err := strconv.Atoi(fields[7]); err == nil {
			return uid
		}
	}
	return Unknown
}

// parse reads an address of the table: the IP in hex, each 32-bit word in the machine's
// (little-endian) order, then the port in hex.
func parse(field string) (netip.AddrPort, bool) {
	ip, port, ok := strings.Cut(field, ":")
	raw, err := hex.DecodeString(ip)
	number, perr := strconv.ParseUint(port, 16, 16)
	if !ok || err != nil || perr != nil || (len(raw) != 4 && len(raw) != 16) {
		return netip.AddrPort{}, false
	}
	for word := 0; word < len(raw); word += 4 {
		raw[word], raw[word+1], raw[word+2], raw[word+3] = raw[word+3], raw[word+2], raw[word+1], raw[word]
	}
	addr, _ := netip.AddrFromSlice(raw)
	return unmap(netip.AddrPortFrom(addr, uint16(number))), true
}

// unmap turns an IPv4 address written as IPv6 (::ffff:a.b.c.d) into the IPv4 one.
func unmap(addr netip.AddrPort) netip.AddrPort {
	return netip.AddrPortFrom(addr.Addr().Unmap(), addr.Port())
}
