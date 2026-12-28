/*
 * Copyright (C) 2026 Franklin D. Amador
 *
 * This software is dual-licensed under the terms of the GPL v3.0 and
 * a commercial license. You may choose to use this software under either
 * license.
 *
 * See the LICENSE files in the project root for full license text.
 */

package plc4x

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/apache/plc4x/plc4go/spi/transports/can"
	"github.com/apache/plc4x/plc4go/spi/transports/virtualcan"
	"github.com/apiarytech/honeycomb"
	plc "github.com/apiarytech/royaljelly/iec"
)

// canNode is a bare node on a virtual CAN bus.
func canNode(t *testing.T, bus string) *virtualcan.TransportInstance {
	t.Helper()
	n := virtualcan.NewTransportInstance(bus)
	if err := n.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = n.Close() })
	return n
}

func nextFrame(t *testing.T, n *virtualcan.TransportInstance) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	record, err := n.Read(ctx, can.FrameSize)
	if err != nil {
		t.Fatalf("no frame: %v", err)
	}
	f, err := can.Decode(record)
	if err != nil {
		t.Fatal(err)
	}
	return f.String()
}

func sendFrame(t *testing.T, n *virtualcan.TransportInstance, f can.Frame) {
	t.Helper()
	record, err := f.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if err := n.Write(t.Context(), record); err != nil {
		t.Fatal(err)
	}
}

// startConnector runs a connector and returns what stops it.
func startConnector(t *testing.T, c *Connector) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = c.Run(ctx); close(done) }()
	stopped := false
	stop := func() {
		if !stopped {
			stopped = true
			cancel()
			<-done
		}
	}
	t.Cleanup(stop)
	return stop
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s: not in 5 s", what)
		}
	}
}

func tagIs(db *honeycomb.TagDatabase, tag string, want any) func() bool {
	return func() bool {
		v, err := db.GetTagValue(tag)
		return err == nil && v == want
	}
}

// TestGenericCANFrames: the outputs of one identifier go out as one frame,
// at the start, on a change of one of them, and with the safe values.
func TestGenericCANFrames(t *testing.T) {
	node := canNode(t, t.Name())
	db := honeycomb.NewTagDatabase()
	addTag(t, db, "Speed", honeycomb.TypeINT, plc.INT(1000))
	addTag(t, db, "Enable", honeycomb.TypeBOOL, plc.BOOL(true))
	addTag(t, db, "Lamp", honeycomb.TypeBOOL, plc.BOOL(true))
	addTag(t, db, "Level", honeycomb.TypeREAL, plc.REAL(0))
	addTag(t, db, "Gone", honeycomb.TypeINT, plc.INT(0))
	safe := out("Enable", "0x201/2.0:BOOLEAN")
	safe.SafeValue = false
	c, err := New(db, []Connection{{
		Name: "drive", URL: "genericcan:virtualcan://" + t.Name() + "?stale-after-ms=300&request-timeout-ms=50", Mode: Poll, Interval: 20 * time.Millisecond,
		Bindings: []Binding{
			out("Speed", "0x201/0:INTEGER16"), safe,
			out("Lamp", "514/0.3:BOOLEAN"),
			{Tag: "Level", Address: "0x18FEF100/1:UNSIGNED16", Direction: Input},
			{Tag: "Gone", Address: "0x300/0:INTEGER16", Direction: Input},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	stop := startConnector(t, c)

	want := func(f string) {
		t.Helper()
		if got := nextFrame(t, node); got != f {
			t.Fatalf("frame %s, want %s", got, f)
		}
	}
	want("can{id: 0x201, data: E8 03 01}")
	want("can{id: 0x202, data: 08}")
	if err := db.SetTagValue("Speed", plc.INT(-1)); err != nil {
		t.Fatal(err)
	}
	want("can{id: 0x201, data: FF FF 01}")

	sendFrame(t, node, can.Frame{ID: 0x18FEF100, Extended: true, Data: []byte{0, 0x2C, 1}})
	eventually(t, "Level", tagIs(db, "Level", plc.REAL(300)))
	quality := func(tag string, q honeycomb.Quality) func() bool {
		return func() bool { v, ok := db.GetTag(tag); return ok && v.Quality == q }
	}
	eventually(t, "Level good", quality("Level", honeycomb.QualityGood))
	eventually(t, "Gone uncertain", quality("Gone", honeycomb.QualityUncertain))
	// The device goes silent.
	eventually(t, "Level uncertain", quality("Level", honeycomb.QualityUncertain))

	stop()
	want("can{id: 0x201, data: FF FF 00}") // Speed has no safe value and keeps its own
}

func TestFrameOf(t *testing.T) {
	for address, want := range map[string]string{
		"0x201/0:INTEGER16": "201", "513:BYTE": "201", "0x00000201/1:BYTE": "80000201", "0x18fef100/0:BYTE": "98fef100",
	} {
		if got := frameOf(address); got != want {
			t.Errorf("%s: %s, want %s", address, got, want)
		}
	}
}

// TestCANopenServerByPLC4XClient: one connector is the CANopen device,
// another the client that reads it by SDO and PDO.
func TestCANopenServerByPLC4XClient(t *testing.T) {
	bus := t.Name()
	device := honeycomb.NewTagDatabase()
	addTag(t, device, "Level", honeycomb.TypeREAL, plc.REAL(1234.4))
	addTag(t, device, "Run", honeycomb.TypeBOOL, plc.BOOL(true))
	addTag(t, device, "Delay", honeycomb.TypeTIME, plc.TIME(2*time.Second))
	addTag(t, device, "Setpoint", honeycomb.TypeINT, plc.INT(0))
	addTag(t, device, "Start", honeycomb.TypeBOOL, plc.BOOL(false))
	server := Connection{
		Name: "slave", URL: "canopen:virtualcan://" + bus + "?node-id=10&auto-start=true&heartbeat-interval-ms=50&pdo-interval-ms=30", Mode: Server,
		Bindings: []Binding{
			out("Level", "0x2000/1:UNSIGNED16@TPDO1"),
			out("Run", "0x2000/2:UNSIGNED8"),
			inout("Delay", "0x2001/0:UNSIGNED32"),
			inout("Setpoint", "0x2100/1:INTEGER16@RPDO1"),
			inout("Start", "0x2100/2:BOOLEAN@RPDO1"),
		},
	}
	writes := make(chan string, 100)
	s, err := New(device, []Connection{server}, WithServerWrites(func(_, tag string, _ any, from string) { writes <- tag + " " + from }))
	if err != nil {
		t.Fatal(err)
	}
	startConnector(t, s)

	db := honeycomb.NewTagDatabase()
	addTag(t, db, "Level", honeycomb.TypeUINT, plc.UINT(0))
	addTag(t, db, "Run", honeycomb.TypeUSINT, plc.USINT(0))
	addTag(t, db, "Delay", honeycomb.TypeUDINT, plc.UDINT(3500))
	c, err := New(db, []Connection{{
		Name: "master", URL: "canopen:virtualcan://" + bus, Mode: Poll, Interval: 20 * time.Millisecond,
		Bindings: []Binding{
			{Tag: "Level", Address: "TRANSMIT_PDO_1:10:UNSIGNED16", Direction: Input},
			{Tag: "Run", Address: "SDO:10:0x2000/2:UNSIGNED8", Direction: Input},
			out("Delay", "SDO:10:0x2001/0:UNSIGNED32"),
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	startConnector(t, c)
	eventually(t, "Level by PDO", tagIs(db, "Level", plc.UINT(1234)))
	eventually(t, "Run by SDO", tagIs(db, "Run", plc.USINT(1)))
	eventually(t, "Delay", tagIs(device, "Delay", plc.TIME(3500*time.Millisecond)))

	// The master sends its PDO over and over: one write for each change.
	node := canNode(t, bus)
	for range 5 {
		sendFrame(t, node, can.Frame{ID: 0x20A, Data: []byte{0xFE, 0xFF, 1}})
	}
	eventually(t, "Setpoint", tagIs(device, "Setpoint", plc.INT(-2)))
	eventually(t, "Start", tagIs(device, "Start", plc.BOOL(true)))
	time.Sleep(50 * time.Millisecond)
	var got []string
	for len(writes) > 0 {
		got = append(got, <-writes)
	}
	if text := strings.Join(got, ", "); text != "Delay SDO, Setpoint RPDO 1, Start RPDO 1" {
		t.Errorf("writes %s", text)
	}

	eds, err := CANopenEDS(server)
	if err != nil || !strings.Contains(eds, "ParameterName=Setpoint") {
		t.Errorf("EDS %v: %s", err, eds)
	}
}

func TestCANopenServerErrors(t *testing.T) {
	for name, test := range map[string]struct {
		url     string
		binding Binding
		want    string
	}{
		"no node id":       {"canopen:virtualcan://b", out("A", "0x2000/0:INTEGER16"), "node-id"},
		"node id 200":      {"canopen:virtualcan://b?node-id=200", out("A", "0x2000/0:INTEGER16"), "1 to 127"},
		"no interface":     {"canopen:socketcan://?node-id=1", out("A", "0x2000/0:INTEGER16"), "no CAN interface"},
		"transport":        {"canopen:tcp://b?node-id=1", out("A", "0x2000/0:INTEGER16"), "socketcan"},
		"heartbeat":        {"canopen://can0?node-id=1&heartbeat-interval-ms=x", out("A", "0x2000/0:INTEGER16"), "heartbeat-interval-ms"},
		"address":          {"canopen://can0?node-id=1", out("A", "holding-register:1"), "0x2000/1:UNSIGNED16@TPDO1"},
		"type":             {"canopen://can0?node-id=1", out("A", "0x2000/0:INT"), "object 0x2000/0 (A)"},
		"read only RPDO":   {"canopen://can0?node-id=1", out("A", "0x2000/0:INTEGER16@RPDO1"), "writable"},
		"profile's object": {"canopen://can0?node-id=1", out("A", "0x1000/0:INTEGER16"), "0x2000..0xBFFF"},
	} {
		db := honeycomb.NewTagDatabase()
		addTag(t, db, "A", honeycomb.TypeINT, plc.INT(1))
		_, err := New(db, []Connection{{Name: "s", URL: test.url, Mode: Server, Bindings: []Binding{test.binding}}})
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: %v, want %q", name, err, test.want)
		}
	}
}
