package service

import (
	"bytes"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/dushixiang/uart_sms_forwarder/config"
	"go.bug.st/serial"
)

type fakeSIMPort struct {
	input  *bytes.Buffer
	closed bool
}

func (p *fakeSIMPort) Read(b []byte) (int, error)                           { return p.input.Read(b) }
func (p *fakeSIMPort) Write(b []byte) (int, error)                          { return len(b), nil }
func (p *fakeSIMPort) SetMode(*serial.Mode) error                           { return nil }
func (p *fakeSIMPort) Drain() error                                         { return nil }
func (p *fakeSIMPort) ResetInputBuffer() error                              { return nil }
func (p *fakeSIMPort) ResetOutputBuffer() error                             { return nil }
func (p *fakeSIMPort) SetDTR(bool) error                                    { return nil }
func (p *fakeSIMPort) SetRTS(bool) error                                    { return nil }
func (p *fakeSIMPort) GetModemStatusBits() (*serial.ModemStatusBits, error) { return nil, nil }
func (p *fakeSIMPort) SetReadTimeout(time.Duration) error                   { return nil }
func (p *fakeSIMPort) Close() error                                         { p.closed = true; return nil }
func (p *fakeSIMPort) Break(time.Duration) error                            { return nil }

func statusFrame(iccid string) string {
	return fmt.Sprintf("SMS_START:{\"type\":\"status_response\",\"mobile\":{\"sim_ready\":true,\"iccid\":%q}}:SMS_END\r\n", iccid)
}

func TestSIMDiscoveryMatchesIdentityWhenPortsSwap(t *testing.T) {
	const a = "12345678901234567890"
	const b = "98765432109876543210"
	d := newSIMDiscovery([]config.SerialDeviceConfig{{ICCID: a}, {ICCID: b}})
	d.enumerate = func() []simCandidate { return []simCandidate{{"port1", "session1"}, {"port2", "session2"}} }
	opened := map[string]int{}
	d.open = func(path string) (serial.Port, error) {
		opened[path]++
		id := b
		if path == "port2" {
			id = a
		}
		return &fakeSIMPort{input: bytes.NewBufferString(statusFrame(id) + statusFrame(id))}, nil
	}
	portA, pathA, keyA, _, err := d.acquire(a)
	if err != nil || pathA != "port2" {
		t.Fatalf("first SIM binding: path=%s err=%v", pathA, err)
	}
	portB, pathB, keyB, _, err := d.acquire(b)
	if err != nil || pathB != "port1" {
		t.Fatalf("second SIM binding: path=%s err=%v", pathB, err)
	}
	if opened["port1"] != 1 || opened["port2"] != 1 {
		t.Fatalf("port opened more than once: %v", opened)
	}
	portA.Close()
	portB.Close()
	d.release(keyA)
	d.release(keyB)
}

func TestSIMProbePreservesPrecedingFrameAndLeavesFollowingBytes(t *testing.T) {
	const iccid = "12345678901234567890"
	before := "SMS_START:{\"type\":\"incoming_sms\"}:SMS_END"
	after := "SMS_START:{\"type\":\"heartbeat\"}:SMS_END\r\n"
	p := &fakeSIMPort{input: bytes.NewBufferString(before + "\r\n" + statusFrame(iccid) + after)}
	got, frames, err := probeSIM(p)
	if err != nil || got != iccid || len(frames) != 1 || frames[0] != before {
		t.Fatalf("probe result: %q %v %v", got, frames, err)
	}
	rest, _ := io.ReadAll(p.input)
	if string(rest) != after {
		t.Fatal("probe consumed following frame")
	}
}

func TestSIMIdentityConfigRejectsPartialAndDuplicateBindings(t *testing.T) {
	const a = "12345678901234567890"
	for _, devices := range [][]config.SerialDeviceConfig{
		{{ID: "a", ICCID: a}, {ID: "b", Port: "port2"}},
		{{ID: "a", ICCID: a}, {ID: "b", ICCID: a}},
		{{ID: "a", ICCID: a + "F"}, {ID: "b", ICCID: a}},
		{{ID: "a", ICCID: "unknown"}},
	} {
		if _, _, err := normalizeSerialDevices(config.SerialConfig{Devices: devices}); err == nil {
			t.Fatal("unsafe configuration accepted")
		}
	}
}

func TestSIMIdentityPaddingNormalization(t *testing.T) {
	const identity = "1234567890123456789"
	for _, input := range []string{identity, identity + "F", identity + "f"} {
		if got := normalizeSIMIdentity(input); got != identity || !validSIMIdentity(got) {
			t.Fatalf("padding not normalized")
		}
	}
	p := &fakeSIMPort{input: bytes.NewBufferString(statusFrame(identity + "F"))}
	got, _, err := probeSIM(p)
	if err != nil || got != identity {
		t.Fatal("padded identity did not match")
	}
}

func TestChoosePhoneNumberPrefersDeviceAndDoesNotInventNumber(t *testing.T) {
	cases := []struct{ reported, configured, want, source string }{
		{"+441234567890", "+449999999999", "+441234567890", "sim"},
		{"unknown", "+449999999999", "+449999999999", "configured"},
		{"", "", "", "unavailable"},
	}
	for _, c := range cases {
		number, source := choosePhoneNumber(c.reported, c.configured)
		if number != c.want || source != c.source {
			t.Fatalf("incorrect number selection for source %s", c.source)
		}
	}
}

func TestSIMDiscoveryRejectsUnknownCard(t *testing.T) {
	const known = "12345678901234567890"
	const unknown = "99999999999999999999"
	d := newSIMDiscovery([]config.SerialDeviceConfig{{ICCID: known}})
	d.enumerate = func() []simCandidate { return []simCandidate{{"port1", "session1"}} }
	var opened *fakeSIMPort
	d.open = func(string) (serial.Port, error) {
		opened = &fakeSIMPort{input: bytes.NewBufferString(statusFrame(unknown))}
		return opened, nil
	}
	if _, _, _, _, err := d.acquire(known); err == nil {
		t.Fatal("unknown SIM was assigned")
	}
	if opened == nil || !opened.closed || len(d.claimed) != 0 {
		t.Fatal("unknown SIM was not released")
	}
}

func TestParkedSIMIsRevalidatedBeforeUse(t *testing.T) {
	const a = "12345678901234567890"
	const b = "98765432109876543210"
	d := newSIMDiscovery([]config.SerialDeviceConfig{{ICCID: a}, {ICCID: b}})
	d.enumerate = func() []simCandidate { return []simCandidate{{"port1", "session1"}} }
	p := &fakeSIMPort{input: bytes.NewBufferString(statusFrame(a))}
	d.parked[b] = parkedSIM{port: p, candidate: simCandidate{"port1", "session1"}}
	d.claimed["session1"] = true
	d.bound[b] = "session1"
	d.open = func(string) (serial.Port, error) { return nil, fmt.Errorf("unavailable") }
	if _, _, _, _, err := d.acquire(b); err == nil {
		t.Fatal("changed SIM was assigned")
	}
	if !p.closed {
		t.Fatal("changed SIM port was not closed")
	}
}

func TestSIMDiscoveryReconnectsAfterPortChanges(t *testing.T) {
	const iccid = "12345678901234567890"
	d := newSIMDiscovery([]config.SerialDeviceConfig{{ICCID: iccid}})
	current := simCandidate{"old-port", "old-session"}
	d.enumerate = func() []simCandidate { return []simCandidate{current} }
	d.open = func(string) (serial.Port, error) {
		return &fakeSIMPort{input: bytes.NewBufferString(statusFrame(iccid))}, nil
	}
	p, path, key, _, err := d.acquire(iccid)
	if err != nil || path != "old-port" {
		t.Fatalf("initial connection failed: %s %v", path, err)
	}
	p.Close()
	d.release(key)
	current = simCandidate{"new-port", "new-session"}
	p, path, key, _, err = d.acquire(iccid)
	if err != nil || path != "new-port" {
		t.Fatalf("reconnection failed: %s %v", path, err)
	}
	p.Close()
	d.release(key)
}
