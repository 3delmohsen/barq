package ipc

import (
	"errors"
	"net"
	"unsafe"

	"golang.org/x/sys/windows"
)

// PID is the process that answers. Windows knows it, so nobody has to be found
// by the name of a file or a window.
func (c *Client) PID() (uint32, error) {
	u, ok := c.c.(*net.UnixConn)
	if !ok {
		return 0, errors.New("not a socket")
	}
	raw, err := u.SyscallConn()
	if err != nil {
		return 0, err
	}
	const peerPID = 0x58000100 // SIO_AF_UNIX_GETPEERPID
	var pid, n uint32
	var asked error
	err = raw.Control(func(fd uintptr) {
		asked = windows.WSAIoctl(windows.Handle(fd), peerPID, nil, 0, (*byte)(unsafe.Pointer(&pid)), uint32(unsafe.Sizeof(pid)), &n, nil, 0)
	})
	return pid, errors.Join(err, asked)
}
