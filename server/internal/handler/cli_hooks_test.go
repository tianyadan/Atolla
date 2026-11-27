package handler

import "testing"

func TestRequestIsLoopback(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:8080", "[::1]:8080", "localhost:8080"} {
		if !requestIsLoopback(addr) {
			t.Fatalf("want loopback: %s", addr)
		}
	}
	if requestIsLoopback("192.168.1.2:8080") {
		t.Fatal("LAN address must not reach internal hook endpoint")
	}
}
