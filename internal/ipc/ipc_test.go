package ipc

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestRoundTrip(t *testing.T) {
	t.Setenv("BARQ_DATA", t.TempDir())
	if _, err := Dial(); err == nil {
		t.Fatal("connected to nothing")
	}
	echo := func(m json.RawMessage) any { return map[string]any{"got": m} }
	l, err := Serve(echo)
	if err != nil {
		t.Fatal(err)
	}
	c, err := Dial()
	if err != nil {
		t.Fatal(err)
	}
	if pid, err := c.PID(); err != nil || pid != uint32(os.Getpid()) {
		t.Fatal("somebody else answers:", pid, err)
	}
	// Line breaks and long messages must arrive as one answer each.
	for _, text := range []string{"مرحبا\nسطر ثان", strings.Repeat("x", 1<<20)} {
		b, _ := json.MarshalIndent(map[string]string{"t": text}, "", "  ")
		out, err := c.Call(b, 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		var v struct{ Got struct{ T string } }
		if json.Unmarshal(out, &v) != nil || v.Got.T != text {
			t.Fatalf("answer is wrong: %.80s", out)
		}
	}
	l.Close()
	c.Close()

	// A socket file left behind by a crash must not stop the next start.
	l, err = Serve(echo)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if c, err = Dial(); err != nil {
		t.Fatal(err)
	}
	c.Close()
}
