package deye

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"testing"
	"time"
)

const protocolTestSerial uint32 = 0x12345678

func TestSolarmanProtocolFramingEndToEnd(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	defer listener.Close()

	serverErrors := make(chan error, 1)
	go func() {
		connection, acceptErr := listener.Accept()
		if acceptErr != nil {
			serverErrors <- acceptErr
			return
		}
		defer connection.Close()
		for requestNumber := 0; requestNumber < expectedChunkCount(); requestNumber++ {
			request, readErr := readV5Frame(connection)
			if readErr != nil {
				serverErrors <- readErr
				return
			}
			response, responseErr := makeReadResponse(request)
			if responseErr != nil {
				serverErrors <- responseErr
				return
			}
			if _, writeErr := connection.Write(response); writeErr != nil {
				serverErrors <- writeErr
				return
			}
		}
		serverErrors <- nil
	}()

	client := NewSnapshotClient(listener.Addr().String(), protocolTestSerial, time.Second, 1, SinglePhase)
	defer client.Close()
	registers, err := client.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	lowest := SinglePhase.RegisterBlocks[0][0]
	highest := SinglePhase.RegisterBlocks[len(SinglePhase.RegisterBlocks)-1][1]
	if registers[lowest] != uint16(lowest) || registers[highest] != uint16(highest) {
		t.Fatalf("unexpected decoded boundary registers: 0x%04X = %#v, 0x%04X = %#v",
			lowest, registers[lowest], highest, registers[highest])
	}
	if err := <-serverErrors; err != nil {
		t.Fatalf("fake Solarman server error = %v", err)
	}
}

// expectedChunkCount mirrors the chunking in readAll so this test stays about V5 framing
// rather than about how many requests the current register blocks happen to need.
func expectedChunkCount() int {
	chunks := 0
	for _, block := range SinglePhase.RegisterBlocks {
		for start := block[0]; start <= block[1]; start += maxRegistersPerRequest {
			chunks++
		}
	}
	return chunks
}

func readV5Frame(reader io.Reader) ([]byte, error) {
	header := make([]byte, 11)
	if _, err := io.ReadFull(reader, header); err != nil {
		return nil, err
	}
	if header[0] != 0xA5 {
		return nil, fmt.Errorf("start marker = 0x%02X", header[0])
	}
	rest := make([]byte, int(binary.LittleEndian.Uint16(header[1:3]))+2)
	if _, err := io.ReadFull(reader, rest); err != nil {
		return nil, err
	}
	frame := append(header, rest...)
	if frame[len(frame)-1] != 0x15 {
		return nil, fmt.Errorf("end marker = 0x%02X", frame[len(frame)-1])
	}
	if got, want := frame[len(frame)-2], checksum8(frame[1:len(frame)-2]); got != want {
		return nil, fmt.Errorf("checksum = 0x%02X, want 0x%02X", got, want)
	}
	return frame, nil
}

func makeReadResponse(request []byte) ([]byte, error) {
	if binary.LittleEndian.Uint16(request[3:5]) != 0x4510 {
		return nil, fmt.Errorf("request control code = 0x%04X", binary.LittleEndian.Uint16(request[3:5]))
	}
	if binary.LittleEndian.Uint32(request[7:11]) != protocolTestSerial {
		return nil, fmt.Errorf("request logger serial = %d", binary.LittleEndian.Uint32(request[7:11]))
	}
	payload := request[11 : len(request)-2]
	if len(payload) != 23 || payload[15] != 1 || payload[16] != 3 {
		return nil, fmt.Errorf("unexpected read payload %x", payload)
	}
	if got, want := binary.LittleEndian.Uint16(payload[21:23]), modbusCRC(payload[15:21]); got != want {
		return nil, fmt.Errorf("request Modbus CRC = 0x%04X, want 0x%04X", got, want)
	}
	start := binary.BigEndian.Uint16(payload[17:19])
	count := binary.BigEndian.Uint16(payload[19:21])

	var business bytes.Buffer
	business.WriteByte(1)
	business.WriteByte(3)
	business.WriteByte(byte(count * 2))
	for offset := uint16(0); offset < count; offset++ {
		if err := binary.Write(&business, binary.BigEndian, start+offset); err != nil {
			return nil, err
		}
	}
	if err := binary.Write(&business, binary.LittleEndian, modbusCRC(business.Bytes())); err != nil {
		return nil, err
	}

	var responsePayload bytes.Buffer
	responsePayload.WriteByte(2)
	responsePayload.WriteByte(1)
	for field := 0; field < 3; field++ {
		if err := binary.Write(&responsePayload, binary.LittleEndian, uint32(0)); err != nil {
			return nil, err
		}
	}
	responsePayload.Write(business.Bytes())

	var frame bytes.Buffer
	frame.WriteByte(0xA5)
	if err := binary.Write(&frame, binary.LittleEndian, uint16(responsePayload.Len())); err != nil {
		return nil, err
	}
	if err := binary.Write(&frame, binary.LittleEndian, uint16(0x1510)); err != nil {
		return nil, err
	}
	frame.Write(request[5:7])
	if err := binary.Write(&frame, binary.LittleEndian, protocolTestSerial); err != nil {
		return nil, err
	}
	frame.Write(responsePayload.Bytes())
	frame.WriteByte(checksum8(frame.Bytes()[1:]))
	frame.WriteByte(0x15)
	return frame.Bytes(), nil
}

func checksum8(value []byte) byte {
	var checksum byte
	for _, current := range value {
		checksum += current
	}
	return checksum
}

func modbusCRC(value []byte) uint16 {
	crc := uint16(0xFFFF)
	for _, current := range value {
		crc ^= uint16(current)
		for range 8 {
			if crc&1 != 0 {
				crc = crc>>1 ^ 0xA001
			} else {
				crc >>= 1
			}
		}
	}
	return crc
}
