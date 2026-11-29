package deye

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
)

var loggerSerialPattern = regexp.MustCompile(`(?m)\bcover_mid\s*=\s*"([0-9]+)"`)

func DiscoverLoggerSerial(ctx context.Context, statusURL, username, password string) (uint32, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, statusURL, nil)
	if err != nil {
		return 0, fmt.Errorf("create logger status request: %w", err)
	}
	request.SetBasicAuth(username, password)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return 0, fmt.Errorf("request logger status: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, response.Body)
		return 0, fmt.Errorf("request logger status: unexpected HTTP status %s", response.Status)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return 0, fmt.Errorf("read logger status: %w", err)
	}
	match := loggerSerialPattern.FindSubmatch(body)
	if len(match) != 2 {
		return 0, fmt.Errorf("logger status does not contain cover_mid")
	}
	serial, err := strconv.ParseUint(string(match[1]), 10, 32)
	if err != nil {
		return 0, fmt.Errorf("parse logger serial %q: %w", match[1], err)
	}
	return uint32(serial), nil
}
