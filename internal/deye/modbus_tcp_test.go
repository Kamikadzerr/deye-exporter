package deye

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

type modbusTestRequest struct {
	transaction   uint16
	startRegister uint16
	registerCount uint16
}

// respondFunc answers one request. A nil response sends nothing; keepOpen false closes
// the connection after the response is written.
type respondFunc func(connectionNumber int, request modbusTestRequest) (response []byte, keepOpen bool)

// fakeModbusServer is a Modbus TCP server that accepts only read-holding-registers
// requests. Any other function code, or a malformed header, is recorded as a violation
// and fails the test, so every test in this file also checks that the reader never
// sends anything but a read.
type fakeModbusServer struct {
	listener    net.Listener
	respond     respondFunc
	mutex       sync.Mutex
	connections int
	violations  []string
}

func startFakeModbusServer(t *testing.T, respond respondFunc) *fakeModbusServer {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	server := &fakeModbusServer{listener: listener, respond: respond}
	go server.acceptLoop()
	t.Cleanup(func() {
		_ = listener.Close()
		server.mutex.Lock()
		defer server.mutex.Unlock()
		for _, violation := range server.violations {
			t.Errorf("fake Modbus server: %s", violation)
		}
	})
	return server
}

func (s *fakeModbusServer) address() string {
	return s.listener.Addr().String()
}

func (s *fakeModbusServer) connectionCount() int {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	return s.connections
}

func (s *fakeModbusServer) acceptLoop() {
	for {
		connection, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.mutex.Lock()
		s.connections++
		connectionNumber := s.connections
		s.mutex.Unlock()
		go s.serve(connection, connectionNumber)
	}
}

func (s *fakeModbusServer) serve(connection net.Conn, connectionNumber int) {
	defer connection.Close()
	for {
		frame := make([]byte, 12)
		if _, err := io.ReadFull(connection, frame); err != nil {
			return
		}
		request, violation := parseModbusTestRequest(frame)
		if violation != "" {
			s.mutex.Lock()
			s.violations = append(s.violations, violation)
			s.mutex.Unlock()
			return
		}
		response, keepOpen := s.respond(connectionNumber, request)
		if response != nil {
			if _, err := connection.Write(response); err != nil {
				return
			}
		}
		if !keepOpen {
			return
		}
	}
}

func parseModbusTestRequest(frame []byte) (modbusTestRequest, string) {
	if protocol := binary.BigEndian.Uint16(frame[2:4]); protocol != 0 {
		return modbusTestRequest{}, fmt.Sprintf("protocol identifier %d, want 0", protocol)
	}
	if length := binary.BigEndian.Uint16(frame[4:6]); length != 6 {
		return modbusTestRequest{}, fmt.Sprintf("length field %d, want 6", length)
	}
	if frame[6] != modbusUnitID {
		return modbusTestRequest{}, fmt.Sprintf("unit %d, want %d", frame[6], modbusUnitID)
	}
	if frame[7] != modbusReadHoldingRegisters {
		return modbusTestRequest{}, fmt.Sprintf("function 0x%02X; only 0x03 (read holding registers) is allowed", frame[7])
	}
	return modbusTestRequest{
		transaction:   binary.BigEndian.Uint16(frame[0:2]),
		startRegister: binary.BigEndian.Uint16(frame[8:10]),
		registerCount: binary.BigEndian.Uint16(frame[10:12]),
	}, ""
}

func modbusTestFrame(transaction uint16, body []byte) []byte {
	frame := binary.BigEndian.AppendUint16(nil, transaction)
	frame = binary.BigEndian.AppendUint16(frame, 0)
	frame = binary.BigEndian.AppendUint16(frame, uint16(len(body)+1))
	frame = append(frame, modbusUnitID)
	return append(frame, body...)
}

func holdingRegistersResponse(request modbusTestRequest, registerCount uint16, value func(register int) uint16) []byte {
	body := []byte{modbusReadHoldingRegisters, byte(2 * registerCount)}
	for offset := range int(registerCount) {
		body = binary.BigEndian.AppendUint16(body, value(int(request.startRegister)+offset))
	}
	return modbusTestFrame(request.transaction, body)
}

func registerAddressValue(register int) uint16 {
	return uint16(register)
}

// singlePhaseDeviceValue answers like an 8 kW single-phase unit: device type 0x0003 at
// 0x0000, the rating at 0x0010/0x0011, and every other register with its own address.
func singlePhaseDeviceValue(register int) uint16 {
	if value, ok := singlePhase8KIdentity[register]; ok {
		return value
	}
	return uint16(register)
}

func answerAll(value func(register int) uint16) respondFunc {
	return func(_ int, request modbusTestRequest) ([]byte, bool) {
		return holdingRegistersResponse(request, request.registerCount, value), true
	}
}

func TestModbusTCPReaderReadsHoldingRegisters(t *testing.T) {
	server := startFakeModbusServer(t, answerAll(registerAddressValue))
	reader := NewModbusTCPReader(server.address(), time.Second)
	defer reader.Close()

	values, err := reader.Read(0x0096, 100)
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}
	if len(values) != 100 || values[0x0096] != 0x0096 || values[0x00F9] != 0x00F9 {
		t.Fatalf("Read() = %d values, 0x0096 = %#v, 0x00F9 = %#v", len(values), values[0x0096], values[0x00F9])
	}
	if _, err := reader.Read(0x003F, 50); err != nil {
		t.Fatalf("second Read() error = %v", err)
	}
	if got := server.connectionCount(); got != 1 {
		t.Fatalf("connections = %d, want 1 reused connection", got)
	}
}

// A reply carrying another request's transaction ID is well-formed data for the wrong
// registers. It must be rejected, and the connection dropped so the next read cannot
// pick up whatever else is still in flight.
func TestModbusTCPReaderRejectsMismatchedTransactionAndRedials(t *testing.T) {
	server := startFakeModbusServer(t, func(connectionNumber int, request modbusTestRequest) ([]byte, bool) {
		if connectionNumber == 1 {
			request.transaction++
		}
		return holdingRegistersResponse(request, request.registerCount, registerAddressValue), true
	})
	reader := NewModbusTCPReader(server.address(), time.Second)
	defer reader.Close()

	if _, err := reader.Read(0x0000, 24); err == nil || !strings.Contains(err.Error(), "transaction") {
		t.Fatalf("Read() error = %v, want transaction mismatch", err)
	}
	if _, err := reader.Read(0x0000, 24); err != nil {
		t.Fatalf("Read() after mismatch error = %v", err)
	}
	if got := server.connectionCount(); got != 2 {
		t.Fatalf("connections = %d, want 2 (dropped after mismatch)", got)
	}
}

func TestModbusTCPReaderReportsException(t *testing.T) {
	server := startFakeModbusServer(t, func(_ int, request modbusTestRequest) ([]byte, bool) {
		return modbusTestFrame(request.transaction, []byte{modbusReadHoldingRegisters | modbusExceptionFlag, 0x0B}), true
	})
	reader := NewModbusTCPReader(server.address(), time.Second)
	defer reader.Close()

	_, err := reader.Read(0x0000, 24)
	if err == nil || !strings.Contains(err.Error(), "exception 11") || !strings.Contains(err.Error(), "gateway target") {
		t.Fatalf("Read() error = %v, want exception 11 named", err)
	}
}

func TestModbusTCPReaderRejectsWrongByteCount(t *testing.T) {
	server := startFakeModbusServer(t, func(_ int, request modbusTestRequest) ([]byte, bool) {
		return holdingRegistersResponse(request, request.registerCount-1, registerAddressValue), true
	})
	reader := NewModbusTCPReader(server.address(), time.Second)
	defer reader.Close()

	if _, err := reader.Read(0x003F, 50); err == nil || !strings.Contains(err.Error(), "data bytes") {
		t.Fatalf("Read() error = %v, want byte count mismatch", err)
	}
}

func TestModbusTCPReaderTimesOutWithoutResponse(t *testing.T) {
	server := startFakeModbusServer(t, func(int, modbusTestRequest) ([]byte, bool) {
		return nil, true
	})
	reader := NewModbusTCPReader(server.address(), 200*time.Millisecond)
	defer reader.Close()

	started := time.Now()
	if _, err := reader.Read(0x0000, 24); err == nil {
		t.Fatal("Read() error = nil, want timeout")
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("Read() took %s, want it bounded by the 200ms timeout", elapsed)
	}
}

func TestModbusTCPReaderRedialsAfterClose(t *testing.T) {
	server := startFakeModbusServer(t, answerAll(registerAddressValue))
	reader := NewModbusTCPReader(server.address(), time.Second)
	defer reader.Close()

	for attempt := 1; attempt <= 2; attempt++ {
		if _, err := reader.Read(0x0138, 12); err != nil {
			t.Fatalf("Read() attempt %d error = %v", attempt, err)
		}
		if err := reader.Close(); err != nil {
			t.Fatalf("Close() error = %v", err)
		}
	}
	if got := server.connectionCount(); got != 2 {
		t.Fatalf("connections = %d, want 2", got)
	}
}

func TestModbusTCPReaderRejectsRequestsOutsideModbusRange(t *testing.T) {
	server := startFakeModbusServer(t, answerAll(registerAddressValue))
	reader := NewModbusTCPReader(server.address(), time.Second)
	defer reader.Close()

	for _, request := range [][2]int{{0x0000, 0}, {0x0000, 126}, {-1, 1}, {0xFFFF, 2}} {
		if _, err := reader.Read(request[0], request[1]); err == nil {
			t.Fatalf("Read(%d, %d) error = nil, want range error", request[0], request[1])
		}
	}
	if got := server.connectionCount(); got != 0 {
		t.Fatalf("connections = %d, want 0 (rejected before dialing)", got)
	}
}

// The startup path end to end over Modbus TCP: identity block, profile auto-detection,
// then a full snapshot in the same chunks the Solarman transport uses.
func TestModbusTCPIdentityAndSnapshotEndToEnd(t *testing.T) {
	server := startFakeModbusServer(t, answerAll(singlePhaseDeviceValue))
	reader := NewModbusTCPReader(server.address(), time.Second)

	identityRegisters, err := ReadIdentityRegisters(reader)
	if err != nil {
		t.Fatalf("ReadIdentityRegisters() error = %v", err)
	}
	profile, err := ResolveProfile(AutoProfile, identityRegisters)
	if err != nil {
		t.Fatalf("ResolveProfile() error = %v", err)
	}
	if profile.Name != SinglePhase.Name {
		t.Fatalf("profile = %q, want %q", profile.Name, SinglePhase.Name)
	}

	client := NewSnapshotClientWithReader(reader, 1, profile)
	defer client.Close()
	registers, err := client.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	lowest := SinglePhase.RegisterBlocks[0][0]
	highest := SinglePhase.RegisterBlocks[len(SinglePhase.RegisterBlocks)-1][1]
	if registers[lowest] != uint16(lowest) || registers[highest] != uint16(highest) {
		t.Fatalf("unexpected boundary registers: 0x%04X = %#v, 0x%04X = %#v",
			lowest, registers[lowest], highest, registers[highest])
	}
	if got := server.connectionCount(); got != 1 {
		t.Fatalf("connections = %d, want identity and snapshot on one connection", got)
	}
}

// A gateway that drops the connection mid-snapshot costs one attempt, not the poll:
// Snapshot closes the reader between attempts and the reader redials.
func TestModbusTCPSnapshotRecoversFromDroppedConnection(t *testing.T) {
	server := startFakeModbusServer(t, func(connectionNumber int, request modbusTestRequest) ([]byte, bool) {
		response := holdingRegistersResponse(request, request.registerCount, registerAddressValue)
		return response, connectionNumber != 1
	})
	reader := NewModbusTCPReader(server.address(), time.Second)
	client := NewSnapshotClientWithReader(reader, 2, SinglePhase)
	defer client.Close()

	registers, err := client.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	if len(registers) == 0 {
		t.Fatal("Snapshot() returned no registers")
	}
	if got := server.connectionCount(); got != 2 {
		t.Fatalf("connections = %d, want 2 (one dropped, one complete)", got)
	}
}
