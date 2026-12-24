// barq-host is the small helper Chrome and Edge start to reach Barq. It only
// passes messages between the browser and the running program, and starts the
// program when it is not running.
package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"barq/internal/ipc"
)

func read(r io.Reader) (json.RawMessage, error) {
	var n uint32
	if err := binary.Read(r, binary.LittleEndian, &n); err != nil {
		return nil, err
	}
	if n == 0 || n > ipc.MaxMessage {
		return nil, errors.New("bad message length")
	}
	b := make([]byte, n)
	_, err := io.ReadFull(r, b)
	return b, err
}

var starting sync.Mutex

// connect reaches the program, and starts it if asked to.
func connect(launch bool) (*ipc.Client, error) {
	c, err := ipc.Dial()
	if err == nil || !launch {
		return c, err
	}
	starting.Lock()
	defer starting.Unlock()
	if c, err = ipc.Dial(); err == nil {
		return c, nil // another message has just started it
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	// The browser ends its helpers together with everything they started, so
	// the program has to be started outside that group when possible.
	const detached, breakaway = 0x00000008, 0x01000000
	start := func(flags uint32) error {
		cmd := exec.Command(filepath.Join(filepath.Dir(exe), "Barq.exe"), "--hidden")
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: flags}
		return cmd.Start()
	}
	if start(detached|breakaway) != nil {
		if err := start(detached); err != nil {
			return nil, err
		}
	}
	for range 60 {
		time.Sleep(250 * time.Millisecond)
		if c, err = ipc.Dial(); err == nil {
			return c, nil
		}
	}
	return nil, err
}

func answer(msg json.RawMessage) json.RawMessage {
	var head struct {
		N    any    `json:"n"` // lets the extension match answers to questions
		Type string `json:"type"`
	}
	_ = json.Unmarshal(msg, &head)
	// Saying hello must not bring back a program the user has closed.
	c, err := connect(head.Type != "hello")
	if err == nil {
		defer c.Close()
		var ans json.RawMessage
		if ans, err = c.Call(msg, 40*time.Second); err == nil {
			return ans
		}
	}
	ans, _ := json.Marshal(map[string]any{"n": head.N, "ok": false, "error": "offline"})
	return ans
}

func main() {
	in := bufio.NewReader(os.Stdin)
	var out sync.Mutex
	var open sync.WaitGroup
	for {
		msg, err := read(in)
		if err != nil {
			break // the browser closed the port
		}
		// A slow server must not hold up the next download, so each question
		// is answered on its own.
		open.Go(func() {
			ans := answer(msg)
			out.Lock()
			defer out.Unlock()
			_, _ = os.Stdout.Write(append(binary.LittleEndian.AppendUint32(nil, uint32(len(ans))), ans...))
		})
	}
	open.Wait()
}
