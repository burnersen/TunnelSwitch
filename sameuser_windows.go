// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

// Who is at the other end of a connection on this computer: Windows keeps a
// table of all connections with the process each belongs to, and a process
// belongs to a user.
package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procGetExtendedTcpTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

const tcpTableOwnerPidConnections = 4

// tcpRow is MIB_TCPROW_OWNER_PID. Addresses and ports are in network order.
type tcpRow struct {
	state      uint32
	localAddr  [4]byte
	localPort  [4]byte
	remoteAddr [4]byte
	remotePort [4]byte
	pid        uint32
}

// sameUser: the connection from client to server was opened by a program of
// the user TunnelSwitch runs as. An error when Windows does not say.
func sameUser(client, server netip.AddrPort) (bool, error) {
	pid, err := ownerOf(client, server)
	if err != nil {
		return false, err
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false, fmt.Errorf("process %d: %w", pid, err)
	}
	defer windows.CloseHandle(process)
	var token windows.Token
	if err := windows.OpenProcessToken(process, windows.TOKEN_QUERY, &token); err != nil {
		return false, fmt.Errorf("token of process %d: %w", pid, err)
	}
	defer token.Close()
	theirs, err := token.GetTokenUser()
	if err != nil {
		return false, err
	}
	mine, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false, err
	}
	return theirs.User.Sid.Equals(mine.User.Sid), nil
}

func ownerOf(client, server netip.AddrPort) (uint32, error) {
	size := uint32(64 << 10)
	for range 5 { // the table may grow between two calls
		buf := make([]byte, size)
		r, _, _ := procGetExtendedTcpTable.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, windows.AF_INET, tcpTableOwnerPidConnections, 0)
		if syscall.Errno(r) == windows.ERROR_INSUFFICIENT_BUFFER {
			size += 16 << 10
			continue
		}
		if r != 0 {
			return 0, fmt.Errorf("GetExtendedTcpTable: %w", syscall.Errno(r))
		}
		n := binary.LittleEndian.Uint32(buf)
		const rowSize = uint32(unsafe.Sizeof(tcpRow{}))
		for i := range min(n, (uint32(len(buf))-4)/rowSize) {
			row := (*tcpRow)(unsafe.Pointer(&buf[4+i*rowSize]))
			if row.end(row.localAddr, row.localPort) == client && row.end(row.remoteAddr, row.remotePort) == server {
				return row.pid, nil
			}
		}
		return 0, errors.New("connection not in the table")
	}
	return 0, errors.New("the table of connections keeps growing")
}

func (*tcpRow) end(addr, port [4]byte) netip.AddrPort {
	return netip.AddrPortFrom(netip.AddrFrom4(addr), binary.BigEndian.Uint16(port[:2]))
}
