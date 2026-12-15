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
	"fmt"
	"strings"
	"testing"
	"time"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	apiValues "github.com/apache/plc4x/plc4go/pkg/api/values"
	spiValues "github.com/apache/plc4x/plc4go/spi/values"
	"github.com/apiarytech/honeycomb"
	plc "github.com/apiarytech/royaljelly/iec"
)

// one is the value of a PLC4X OPC UA read: a list of one element.
func one(v apiValues.PlcValue) apiValues.PlcValue {
	if v != nil && v.IsList() && len(v.GetList()) == 1 {
		return v.GetList()[0]
	}
	return v
}

func TestOPCUAServerByPLC4XClient(t *testing.T) {
	port := freePort(t)
	db := honeycomb.NewTagDatabase()
	addTag(t, db, "Level", honeycomb.TypeREAL, plc.REAL(12.5))
	addTag(t, db, "Count", honeycomb.TypeINT, plc.INT(-7))
	addTag(t, db, "Run", honeycomb.TypeBOOL, plc.BOOL(true))
	addTag(t, db, "Delay", honeycomb.TypeTIME, plc.TIME(2*time.Second))
	c, err := New(db, []Connection{{
		Name: "ua", URL: fmt.Sprintf("opcua:tcp://127.0.0.1:%d?anonymous=write", port), Mode: Server,
		Bindings: []Binding{
			out("Level", "Level"),
			inout("Count", "Count"),
			out("Run", "Pump.Run"),
			inout("Delay", "ns=1;i=9"),
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()

	m, err := NewDriverManagerFor("opcua")
	if err != nil {
		t.Fatal(err)
	}
	conn := connectClient(t, ctx, m, fmt.Sprintf("opcua:tcp://127.0.0.1:%d?discovery=false", port))
	defer conn.Close()

	rr, err := conn.ReadRequestBuilder().
		AddTagAddress("level", "ns=1;s=Level").
		AddTagAddress("count", "ns=1;s=Count").
		AddTagAddress("run", "ns=1;s=Pump.Run").
		AddTagAddress("delay", "ns=1;i=9").
		Build()
	if err != nil {
		t.Fatal(err)
	}
	rres := <-rr.Execute(ctx)
	if rres.GetErr() != nil {
		t.Fatal(rres.GetErr())
	}
	resp := rres.GetResponse()
	for _, n := range []string{"level", "count", "run", "delay"} {
		if code := resp.GetResponseCode(n); code != apiModel.PlcResponseCode_OK {
			t.Fatalf("%s: %s", n, code)
		}
	}
	if v := one(resp.GetValue("level")).GetFloat32(); v != 12.5 {
		t.Errorf("level %v", v)
	}
	if v := one(resp.GetValue("count")).GetInt16(); v != -7 {
		t.Errorf("count %v", v)
	}
	if !one(resp.GetValue("run")).GetBool() {
		t.Errorf("run false")
	}
	if v := one(resp.GetValue("delay")).GetFloat64(); v != 2000 { // a TIME is a Duration in ms
		t.Errorf("delay %v ms", v)
	}

	write := func(address string, v apiValues.PlcValue) apiModel.PlcResponseCode {
		t.Helper()
		wr, err := conn.WriteRequestBuilder().AddTagAddress("w", address, v).Build()
		if err != nil {
			t.Fatal(err)
		}
		res := <-wr.Execute(ctx)
		if res.GetErr() != nil {
			t.Fatal(res.GetErr())
		}
		return res.GetResponse().GetResponseCode("w")
	}
	if code := write("ns=1;s=Count;INT", spiValues.NewPlcINT(1234)); code != apiModel.PlcResponseCode_OK {
		t.Fatalf("write Count: %s", code)
	}
	waitFor(t, func() bool { v, _ := db.GetTagValue("Count"); return v == plc.INT(1234) })
	if code := write("ns=1;i=9;LREAL", spiValues.NewPlcLREAL(1500)); code != apiModel.PlcResponseCode_OK {
		t.Fatalf("write Delay: %s", code)
	}
	waitFor(t, func() bool { v, _ := db.GetTagValue("Delay"); return v == plc.TIME(1500*time.Millisecond) })
	if code := write("ns=1;s=Level;REAL", spiValues.NewPlcREAL(1)); code == apiModel.PlcResponseCode_OK {
		t.Fatalf("read-only Level accepted a write")
	}
	if v, _ := db.GetTagValue("Level"); v != plc.REAL(12.5) {
		t.Fatalf("read-only Level changed: %v", v)
	}
	if st, _ := c.Status("ua"); !st.Connected || st.Reads == 0 || st.Writes == 0 {
		t.Fatalf("server status %+v", st)
	}
}

func TestOPCUAServerURL(t *testing.T) {
	db := honeycomb.NewTagDatabase()
	addTag(t, db, "Level", honeycomb.TypeREAL, plc.REAL(1))
	for url, want := range map[string]string{
		"opcua:tcp://0.0.0.0:4840?interface=eth0":        "",
		"opcua:tcp://0.0.0.0?read-only-interfaces=eth1":  "",
		"opcua://0.0.0.0:4841":                           "",
		"opcua:tcp://0.0.0.0:4840?security=sign-encrypt": "PKI",
		"opcua:tcp://0.0.0.0:4840?security=nope":         "security",
		"opcua:tcp://0.0.0.0:4840?anonymous=maybe":       "anonymous",
		"opcua:tcp://0.0.0.0:4840?users=/x/users":        "sign-and-encrypt",
	} {
		_, err := New(db, []Connection{{Name: "ua", URL: url, Mode: Server, Bindings: []Binding{out("Level", "Level")}}})
		switch {
		case want == "" && err != nil:
			t.Errorf("%s: %v", url, err)
		case want != "" && (err == nil || !strings.Contains(err.Error(), want)):
			t.Errorf("%s: error %v, want one about %s", url, err, want)
		}
	}
	s, err := newOPCUAServer(&Connector{db: db}, Connection{Name: "ua", URL: "opcua:tcp://0.0.0.0?interface=eth1"})
	if err != nil {
		t.Fatal(err)
	}
	if s.listen != "0.0.0.0:4840" || s.iface != "eth1" {
		t.Errorf("listen %q on %q", s.listen, s.iface)
	}
}

func TestOPCUAPasswordHash(t *testing.T) {
	h, err := OPCUAPasswordHash("pw")
	if err != nil || !strings.HasPrefix(h, "pbkdf2-sha256$") {
		t.Fatalf("%q %v", h, err)
	}
}

// TestOPCUAServerServesForcedValue: while a tag is forced the OPC UA server
// serves the forced value, as the other servers do, and the device's value
// again once the force is off.
func TestOPCUAServerServesForcedValue(t *testing.T) {
	db := honeycomb.NewTagDatabase()
	addTag(t, db, "AI1", honeycomb.TypeDINT, plc.DINT(400000))
	c, err := New(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	src := opcuaSource{c, "ua"}
	if v, ok := src.Read("AI1"); !ok || v.Value != plc.DINT(400000) {
		t.Fatalf("before the force: %v %v", v.Value, ok)
	}
	if _, err := db.SetTagForceValue("AI1", plc.DINT(1234)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetTagForced("AI1", true); err != nil {
		t.Fatal(err)
	}
	if v, ok := src.Read("AI1"); !ok || v.Value != plc.DINT(1234) {
		t.Fatalf("forced: served %v (%T), want 1234", v.Value, v.Value)
	}
	if _, err := db.SetTagForced("AI1", false); err != nil {
		t.Fatal(err)
	}
	if v, ok := src.Read("AI1"); !ok || v.Value != plc.DINT(400000) {
		t.Fatalf("force off: served %v, want 400000", v.Value)
	}
}
