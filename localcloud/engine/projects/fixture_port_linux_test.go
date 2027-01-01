package projects

import (
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestApplicationFreePortWithConcurrentEphemeralListeners(t *testing.T) {
	const listenerCount = 64
	listeners := make([]net.Listener, listenerCount)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var listenErr error
	for i := range listeners {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if listenErr == nil {
					listenErr = err
				}
				return
			}
			listeners[i] = listener
		}(i)
	}
	wg.Wait()
	defer func() {
		for _, listener := range listeners {
			if listener != nil {
				_ = listener.Close()
			}
		}
	}()
	if listenErr != nil {
		t.Fatal(listenErr)
	}

	rangeData, err := os.ReadFile("/proc/sys/net/ipv4/ip_local_port_range")
	if err != nil {
		t.Fatal(err)
	}
	bounds := strings.Fields(string(rangeData))
	if len(bounds) != 2 {
		t.Fatalf("unexpected ephemeral port range %q", rangeData)
	}
	first, err := strconv.Atoi(bounds[0])
	if err != nil {
		t.Fatal(err)
	}
	last, err := strconv.Atoi(bounds[1])
	if err != nil {
		t.Fatal(err)
	}

	port := applicationFreePort(t)
	if port >= first && port <= last {
		t.Fatalf("applicationFreePort returned ephemeral port %d (kernel range %d-%d)", port, first, last)
	}
	probe, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatalf("applicationFreePort port %d is not bindable: %v", port, err)
	}
	if err := probe.Close(); err != nil {
		t.Errorf("close probe listener: %v", err)
	}
}
