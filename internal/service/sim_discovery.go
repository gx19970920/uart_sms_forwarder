package service

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dushixiang/uart_sms_forwarder/config"
	"go.bug.st/serial"
)

// simDiscovery serializes probes and prevents two logical devices opening the
// same physical interface. It only probes the known AirM2M VUART interface.
type simDiscovery struct {
	mu        sync.Mutex
	claimed   map[string]bool
	pending   map[string][]string
	known     map[string]bool
	parked    map[string]parkedSIM
	bound     map[string]string
	wake      map[string]chan struct{}
	enumerate func() []simCandidate
	open      func(string) (serial.Port, error)
}

type parkedSIM struct {
	port      serial.Port
	candidate simCandidate
	messages  []string
}

func newSIMDiscovery(devices []config.SerialDeviceConfig) *simDiscovery {
	d := &simDiscovery{claimed: make(map[string]bool), pending: make(map[string][]string), known: make(map[string]bool), parked: make(map[string]parkedSIM), bound: make(map[string]string), wake: make(map[string]chan struct{})}
	d.enumerate = enumerateSIMCandidates
	d.open = func(path string) (serial.Port, error) {
		return serial.Open(path, &serial.Mode{BaudRate: 115200, DataBits: 8, StopBits: serial.OneStopBit, Parity: serial.NoParity})
	}
	for _, device := range devices {
		d.known[device.ICCID] = true
		d.wake[device.ICCID] = make(chan struct{}, 1)
	}
	return d
}

func validSIMIdentity(value string) bool {
	if len(value) < 18 || len(value) > 22 {
		return false
	}
	for _, c := range value {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// Some modems expose the hexadecimal padding nibble F on odd-length ICCIDs.
func normalizeSIMIdentity(value string) string {
	value = strings.ToUpper(strings.TrimSpace(value))
	return strings.TrimSuffix(value, "F")
}

type simCandidate struct{ path, key string }

// A USB by-path entry identifies the VUART, while the session key includes the
// kernel device number so buffered frames cannot follow a replacement device.
func enumerateSIMCandidates() []simCandidate {
	paths, _ := filepath.Glob("/dev/serial/by-path/*:1.6")
	sort.Strings(paths)
	var candidates []simCandidate
	for _, path := range paths {
		tty, err := filepath.EvalSymlinks(path)
		if err != nil {
			continue
		}
		sys, err := filepath.EvalSymlinks(filepath.Join("/sys/class/tty", filepath.Base(tty), "device"))
		if err != nil {
			continue
		}
		for dir := sys; dir != "/" && dir != "."; dir = filepath.Dir(dir) {
			vendor, e1 := os.ReadFile(filepath.Join(dir, "idVendor"))
			product, e2 := os.ReadFile(filepath.Join(dir, "idProduct"))
			devnum, e3 := os.ReadFile(filepath.Join(dir, "devnum"))
			if e1 == nil && e2 == nil && e3 == nil {
				if strings.TrimSpace(string(vendor)) == "19d1" && strings.TrimSpace(string(product)) == "0001" {
					candidates = append(candidates, simCandidate{path, dir + ":" + strings.TrimSpace(string(devnum))})
				}
				break
			}
		}
	}
	return candidates
}

// Read exactly one byte at a time during identification: bytes after the
// status frame stay in the port for the normal listener, including SMS.
func probeSIM(port serial.Port) (string, []string, error) {
	if err := port.SetReadTimeout(250 * time.Millisecond); err != nil {
		return "", nil, err
	}
	cmd, _, err := buildCommandMessage(map[string]string{"action": "get_status"})
	if err != nil {
		return "", nil, err
	}
	if _, err = port.Write(cmd); err != nil {
		return "", nil, err
	}
	deadline := time.Now().Add(4 * time.Second)
	var line []byte
	var pending []string
	var total int
	for time.Now().Before(deadline) {
		var b [1]byte
		n, e := port.Read(b[:])
		if e != nil {
			return "", pending, e
		}
		if n == 0 {
			continue
		}
		total++
		if total > 1024*1024 {
			return "", pending, fmt.Errorf("probe buffer limit reached")
		}
		line = append(line, b[0])
		if b[0] != '\n' {
			continue
		}
		frame := strings.TrimSpace(string(line))
		line = nil
		msg, e := parseSMSFrame(frame)
		if e != nil {
			continue
		}
		if msg.Type == "status_response" {
			var status StatusData
			if json.Unmarshal([]byte(msg.JSON), &status) == nil && status.Mobile.SimReady {
				identity := normalizeSIMIdentity(status.Mobile.Iccid)
				if validSIMIdentity(identity) {
					return identity, pending, nil
				}
			}
			continue
		}
		pending = append(pending, frame)
	}
	return "", pending, fmt.Errorf("SIM identity unavailable")
}

func (d *simDiscovery) acquire(expected string) (serial.Port, string, string, []string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	candidates := d.enumerate()
	active := make(map[string]bool, len(candidates))
	for _, c := range candidates {
		active[c.key] = true
	}
	for key := range d.pending {
		if !active[key] {
			delete(d.pending, key)
		}
	}
	for identity, parked := range d.parked {
		if !active[parked.candidate.key] {
			parked.port.Close()
			delete(d.claimed, parked.candidate.key)
			delete(d.bound, identity)
			delete(d.parked, identity)
		}
	}
	if parked, ok := d.parked[expected]; ok {
		delete(d.parked, expected)
		identity, messages, err := probeSIM(parked.port)
		parked.messages = append(parked.messages, messages...)
		if err == nil && identity == expected {
			if err = parked.port.SetReadTimeout(serial.NoTimeout); err == nil {
				return parked.port, parked.candidate.path, parked.candidate.key, parked.messages, nil
			}
		}
		parked.port.Close()
		delete(d.claimed, parked.candidate.key)
		delete(d.bound, expected)
		d.pending[parked.candidate.key] = append(d.pending[parked.candidate.key], parked.messages...)
	}
	for _, candidate := range candidates {
		if d.claimed[candidate.key] {
			continue
		}
		port, err := d.open(candidate.path)
		if err != nil {
			continue
		}
		identity, messages, err := probeSIM(port)
		d.pending[candidate.key] = append(d.pending[candidate.key], messages...)
		if err != nil || !d.known[identity] {
			port.Close()
			continue
		}
		if _, duplicate := d.bound[identity]; duplicate {
			port.Close()
			continue
		}
		if err := port.SetReadTimeout(serial.NoTimeout); err != nil {
			port.Close()
			continue
		}
		messages = d.pending[candidate.key]
		delete(d.pending, candidate.key)
		d.claimed[candidate.key] = true
		d.bound[identity] = candidate.key
		if identity != expected {
			d.parked[identity] = parkedSIM{port, candidate, messages}
			select {
			case d.wake[identity] <- struct{}{}:
			default:
			}
			continue
		}
		return port, candidate.path, candidate.key, messages, nil
	}
	return nil, "", "", nil, fmt.Errorf("no matching SIM available")
}

func (d *simDiscovery) release(key string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.claimed, key)
	for identity, boundKey := range d.bound {
		if boundKey == key {
			delete(d.bound, identity)
		}
	}
}
