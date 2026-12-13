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
	"net"
	"slices"
	"testing"
	"time"

	"github.com/apiarytech/honeycomb"
	plc "github.com/apiarytech/royaljelly/iec"
	"github.com/apiarytech/waggle/pus"
	"github.com/apiarytech/waggle/pussim"
)

// A connection to a spacecraft (waggle's simulator) over CCSDS space
// packets and PUS-C: on-board parameters read into tags and a tag written
// to a parameter, and ALIVE reading the are-you-alive test.
func TestConnectorCCSDS(t *testing.T) {
	if !slices.Contains(KnownProtocols(), "ccsds") {
		t.Fatalf("ccsds missing from %v", KnownProtocols())
	}
	if c := CapabilitiesOf("ccsds"); c.Subscribe || c.Server || c.Note == "" {
		t.Errorf("ccsds capabilities %+v", c)
	}
	craft := &pussim.Spacecraft{
		Mission: pus.DefaultMission,
		APID:    100,
		Params: []*pussim.Param{
			{ID: 1, Name: "Temperature", Value: pus.FloatValue(pus.Float32, 21.5)},
			{ID: 2, Name: "Setpoint", Value: pus.FloatValue(pus.Float32, 20), Writable: true},
			{ID: 3, Name: "Count", Value: pus.IntValue(pus.Int32, -7)},
			{ID: 4, Name: "Heater", Value: pus.BoolValue(true)},
		},
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	sctx, stop := context.WithCancel(context.Background())
	served := make(chan struct{})
	go func() { defer close(served); _ = craft.ServeListener(sctx, l) }()
	t.Cleanup(func() { stop(); _ = l.Close(); <-served })

	db := honeycomb.NewTagDatabase()
	addTag(t, db, "Temperature", honeycomb.TypeREAL, plc.REAL(0))
	addTag(t, db, "Count", honeycomb.TypeDINT, plc.DINT(0))
	addTag(t, db, "Heater", honeycomb.TypeBOOL, plc.BOOL(false))
	addTag(t, db, "Alive", honeycomb.TypeBOOL, plc.BOOL(false))
	addTag(t, db, "Setpoint", honeycomb.TypeREAL, plc.REAL(18.5))

	connector, err := New(db, []Connection{{
		Name:     "sat",
		URL:      "ccsds:tcp://" + l.Addr().String() + "?apid=100&source-id=1",
		Interval: 50 * time.Millisecond,
		Bindings: []Binding{
			{Tag: "Temperature", Address: "PARAM:1:REAL"},
			{Tag: "Count", Address: "PARAM:3:DINT"},
			{Tag: "Heater", Address: "PARAM:4:BOOL"},
			{Tag: "Alive", Address: "ALIVE"},
			{Tag: "Setpoint", Address: "PARAM:2:REAL", Direction: Output},
		},
	}}, WithErrorHandler(func(name string, err error) { t.Logf("%s: %v", name, err) }))
	if err != nil {
		t.Fatal(err)
	}
	if names := connector.manager.ListDriverNames(); !slices.Equal(names, []string{"ccsds"}) {
		t.Errorf("connector registered %v, want only ccsds", names)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { connector.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()

	want := map[string]any{"Temperature": plc.REAL(21.5), "Count": plc.DINT(-7), "Heater": plc.BOOL(true), "Alive": plc.BOOL(true)}
	waitFor(t, func() bool {
		for name, v := range want {
			if got, _ := db.GetTagValue(name); got != v {
				return false
			}
		}
		return true
	})
	// The output reaches the spacecraft after the connect.
	waitFor(t, func() bool { v, _ := craft.Value(2); return v.Float() == 18.5 })
	if err := db.SetTagValue("Setpoint", plc.REAL(-3.25)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { v, _ := craft.Value(2); return v.Float() == -3.25 })
	if s, _ := connector.Status("sat"); !s.Connected || s.LastRead.IsZero() {
		t.Errorf("unexpected status %+v", s)
	}
}
