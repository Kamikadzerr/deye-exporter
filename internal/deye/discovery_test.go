package deye

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDiscoverLoggerSerial(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		user, password, ok := request.BasicAuth()
		if !ok || user != "admin" || password != "secret" {
			http.Error(response, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = response.Write([]byte(`<script>var cover_mid = "1234567890";</script>`))
	}))
	defer server.Close()
	serial, err := DiscoverLoggerSerial(context.Background(), server.URL, "admin", "secret")
	if err != nil {
		t.Fatalf("DiscoverLoggerSerial() error = %v", err)
	}
	if serial != 1234567890 {
		t.Fatalf("serial = %d", serial)
	}
}

func TestDiscoverLoggerSerialRejectsMissingValue(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		_, _ = response.Write([]byte("no serial here"))
	}))
	defer server.Close()
	if _, err := DiscoverLoggerSerial(context.Background(), server.URL, "", ""); err == nil {
		t.Fatal("DiscoverLoggerSerial() error = nil, want error")
	}
}
