//go:build windows

package main

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	fBinary    = 0x00000001
	fParity    = 0x00000002
	fDtrEnable = 0x00000010
	fRtsEnable = 0x00001000
)

type windowsSerialSession struct {
	port   string
	config serialConfig
	handle windows.Handle
	mu     sync.Mutex
}

func listSerialPorts() ([]map[string]any, error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DEVICEMAP\SERIALCOMM`, registry.QUERY_VALUE)
	if err != nil {
		if err == registry.ErrNotExist {
			return []map[string]any{}, nil
		}
		return nil, fmt.Errorf("open serial port registry: %w", err)
	}
	defer key.Close()
	names, err := key.ReadValueNames(0)
	if err != nil {
		return nil, fmt.Errorf("read serial port registry: %w", err)
	}
	ports := make([]map[string]any, 0, len(names))
	for _, name := range names {
		value, _, err := key.GetStringValue(name)
		if err != nil {
			continue
		}
		ports = append(ports, map[string]any{
			"port":        strings.ToUpper(strings.TrimSpace(value)),
			"device_path": `\\.\` + strings.ToUpper(strings.TrimSpace(value)),
			"driver_key":  name,
		})
	}
	sort.Slice(ports, func(i, j int) bool {
		return ports[i]["port"].(string) < ports[j]["port"].(string)
	})
	return ports, nil
}

func openSerialSession(config serialConfig) (serialSession, error) {
	path := config.Port
	if strings.HasPrefix(strings.ToUpper(path), "COM") {
		path = `\\.\` + path
	}
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, fmt.Errorf("serial port path is invalid: %w", err)
	}
	handle, err := windows.CreateFile(ptr, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", config.Port, err)
	}
	session := &windowsSerialSession{port: config.Port, config: config, handle: handle}
	if err := session.configure(); err != nil {
		_ = windows.CloseHandle(handle)
		return nil, err
	}
	return session, nil
}

func (s *windowsSerialSession) configure() error {
	var dcb windows.DCB
	dcb.DCBlength = uint32(unsafe.Sizeof(dcb))
	if err := windows.GetCommState(s.handle, &dcb); err != nil {
		return fmt.Errorf("read serial port state: %w", err)
	}
	dcb.BaudRate = uint32(s.config.BaudRate)
	dcb.ByteSize = uint8(s.config.DataBits)
	dcb.Flags = fBinary | fDtrEnable | fRtsEnable
	dcb.Parity = parityValue(s.config.Parity)
	if s.config.Parity != "none" {
		dcb.Flags |= fParity
	}
	switch s.config.StopBits {
	case 2:
		dcb.StopBits = 2
	default:
		dcb.StopBits = 0
	}
	if err := windows.SetCommState(s.handle, &dcb); err != nil {
		return fmt.Errorf("configure serial port: %w", err)
	}
	timeouts := windows.CommTimeouts{
		ReadIntervalTimeout:         0xFFFFFFFF,
		ReadTotalTimeoutMultiplier:  0,
		ReadTotalTimeoutConstant:    0,
		WriteTotalTimeoutMultiplier: 0,
		WriteTotalTimeoutConstant:   uint32(s.config.TimeoutMS),
	}
	if err := windows.SetCommTimeouts(s.handle, &timeouts); err != nil {
		return fmt.Errorf("configure serial timeouts: %w", err)
	}
	return nil
}

func (s *windowsSerialSession) Info() map[string]any {
	return map[string]any{
		"port":      s.config.Port,
		"baud_rate": s.config.BaudRate,
		"data_bits": s.config.DataBits,
		"stop_bits": s.config.StopBits,
		"parity":    s.config.Parity,
		"state":     "open",
	}
}

func (s *windowsSerialSession) Write(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var written uint32
	if err := windows.WriteFile(s.handle, data, &written, nil); err != nil {
		return fmt.Errorf("write %s: %w", s.port, err)
	}
	return nil
}

func (s *windowsSerialSession) Read(timeout time.Duration, maxBytes int) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	deadline := time.Now().Add(timeout)
	buffer := make([]byte, 0, maxBytes)
	chunk := make([]byte, 4096)
	for time.Now().Before(deadline) && len(buffer) < maxBytes {
		var read uint32
		err := windows.ReadFile(s.handle, chunk, &read, nil)
		if err != nil && err != windows.ERROR_OPERATION_ABORTED {
			return buffer, fmt.Errorf("read %s: %w", s.port, err)
		}
		if read > 0 {
			remaining := maxBytes - len(buffer)
			if int(read) > remaining {
				read = uint32(remaining)
			}
			buffer = append(buffer, chunk[:read]...)
			if len(buffer) >= maxBytes {
				break
			}
			continue
		}
		time.Sleep(15 * time.Millisecond)
	}
	return buffer, nil
}

func (s *windowsSerialSession) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.handle == 0 {
		return nil
	}
	err := windows.CloseHandle(s.handle)
	s.handle = 0
	if err != nil {
		return fmt.Errorf("close %s: %w", s.port, err)
	}
	return nil
}

func parityValue(parity string) uint8 {
	switch parity {
	case "odd":
		return 1
	case "even":
		return 2
	case "mark":
		return 3
	case "space":
		return 4
	default:
		return 0
	}
}
