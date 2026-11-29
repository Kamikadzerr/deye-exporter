package deye

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"time"
)

// Transports name how the exporter reaches the inverter.
const (
	// TransportSolarman talks Solarman V5 to a Solarman data logger (TCP 8899).
	TransportSolarman = "solarman"
	// TransportModbusTCP talks plain Modbus TCP, for example to an RS485-to-Ethernet
	// gateway wired to the inverter's Modbus port (TCP 502).
	TransportModbusTCP = "modbus-tcp"
)

// DefaultPort returns the conventional TCP port for a transport, or 0 if the transport
// is unknown.
func DefaultPort(transport string) int {
	switch transport {
	case TransportSolarman:
		return 8899
	case TransportModbusTCP:
		return 502
	default:
		return 0
	}
}

const (
	modbusReadHoldingRegisters = 0x03
	modbusExceptionFlag        = 0x80
	modbusUnitID               = 1
	modbusMaxReadCount         = 125
	modbusHeaderLength         = 7
	modbusMaxBodyLength        = 253
)

// ModbusTCPReader reads holding registers from a Modbus TCP server. It only ever builds
// function 0x03 (read holding registers) requests: there is no write path, matching the
// Solarman transport.
//
// A Modbus response does not repeat the start address it answers, so a late reply to a
// timed-out request would decode as valid data for the next request's registers. Every
// response is therefore matched on transaction, protocol, unit, function and byte count,
// and the connection is dropped after any error so nothing stale can be read later.
type ModbusTCPReader struct {
	address     string
	timeout     time.Duration
	connection  net.Conn
	transaction uint16
}

func NewModbusTCPReader(address string, timeout time.Duration) *ModbusTCPReader {
	return &ModbusTCPReader{address: address, timeout: timeout}
}

// Read returns exactly registerCount values keyed by absolute register address. It dials
// on first use and again after Close or any error.
func (r *ModbusTCPReader) Read(startRegister, registerCount int) (map[int]uint16, error) {
	if startRegister < 0 || registerCount < 1 || registerCount > modbusMaxReadCount ||
		startRegister+registerCount-1 > 0xFFFF {
		return nil, fmt.Errorf("read holding registers 0x%04X+%d: request outside the Modbus range", startRegister, registerCount)
	}
	values, err := r.exchange(uint16(startRegister), uint16(registerCount))
	if err != nil {
		_ = r.Close()
		return nil, err
	}
	return values, nil
}

func (r *ModbusTCPReader) Close() error {
	if r.connection == nil {
		return nil
	}
	err := r.connection.Close()
	r.connection = nil
	return err
}

func (r *ModbusTCPReader) exchange(startRegister, registerCount uint16) (map[int]uint16, error) {
	if r.connection == nil {
		connection, err := net.DialTimeout("tcp", r.address, r.timeout)
		if err != nil {
			return nil, fmt.Errorf("connect to Modbus TCP server %s: %w", r.address, err)
		}
		r.connection = connection
	}
	if err := r.connection.SetDeadline(time.Now().Add(r.timeout)); err != nil {
		return nil, fmt.Errorf("set Modbus TCP deadline: %w", err)
	}

	r.transaction++
	transaction := r.transaction
	request := make([]byte, modbusHeaderLength+5)
	binary.BigEndian.PutUint16(request[0:2], transaction)
	binary.BigEndian.PutUint16(request[2:4], 0) // protocol identifier: Modbus
	binary.BigEndian.PutUint16(request[4:6], 6) // unit, function, start, count
	request[6] = modbusUnitID
	request[7] = modbusReadHoldingRegisters
	binary.BigEndian.PutUint16(request[8:10], startRegister)
	binary.BigEndian.PutUint16(request[10:12], registerCount)
	if _, err := r.connection.Write(request); err != nil {
		return nil, fmt.Errorf("send Modbus TCP request: %w", err)
	}

	header := make([]byte, modbusHeaderLength)
	if _, err := io.ReadFull(r.connection, header); err != nil {
		return nil, fmt.Errorf("read Modbus TCP response header: %w", err)
	}
	responseTransaction := binary.BigEndian.Uint16(header[0:2])
	protocol := binary.BigEndian.Uint16(header[2:4])
	length := int(binary.BigEndian.Uint16(header[4:6]))
	unit := header[6]
	if responseTransaction != transaction {
		return nil, fmt.Errorf("match Modbus TCP response: transaction %d, want %d", responseTransaction, transaction)
	}
	if protocol != 0 {
		return nil, fmt.Errorf("match Modbus TCP response: protocol identifier %d, want 0", protocol)
	}
	if unit != modbusUnitID {
		return nil, fmt.Errorf("match Modbus TCP response: unit %d, want %d", unit, modbusUnitID)
	}
	if length < 3 || length-1 > modbusMaxBodyLength {
		return nil, fmt.Errorf("match Modbus TCP response: length field %d is invalid", length)
	}

	body := make([]byte, length-1)
	if _, err := io.ReadFull(r.connection, body); err != nil {
		return nil, fmt.Errorf("read Modbus TCP response body: %w", err)
	}
	function := body[0]
	if function == modbusReadHoldingRegisters|modbusExceptionFlag {
		return nil, fmt.Errorf("read holding registers: Modbus exception %d (%s)", body[1], modbusExceptionName(body[1]))
	}
	if function != modbusReadHoldingRegisters {
		return nil, fmt.Errorf("match Modbus TCP response: function 0x%02X, want 0x%02X", function, modbusReadHoldingRegisters)
	}
	byteCount := int(body[1])
	if byteCount != 2*int(registerCount) || len(body) != 2+byteCount {
		return nil, fmt.Errorf("match Modbus TCP response: %d data bytes in a %d-byte body, want %d registers",
			byteCount, len(body), registerCount)
	}

	values := make(map[int]uint16, registerCount)
	for offset := range int(registerCount) {
		values[int(startRegister)+offset] = binary.BigEndian.Uint16(body[2+2*offset:])
	}
	return values, nil
}

// modbusExceptionName names the exception codes a Deye inverter or a gateway in front of
// it is likely to return. Codes 10 and 11 come from the gateway, not the inverter.
func modbusExceptionName(code byte) string {
	switch code {
	case 1:
		return "illegal function"
	case 2:
		return "illegal data address"
	case 3:
		return "illegal data value"
	case 4:
		return "server device failure"
	case 6:
		return "server device busy"
	case 10:
		return "gateway path unavailable"
	case 11:
		return "gateway target device failed to respond"
	default:
		return "unknown exception"
	}
}
