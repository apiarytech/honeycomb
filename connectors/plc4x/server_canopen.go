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

// A CANopen server connection: the PLC4X fork's CANopen device (plc4go
// pkg/server/canopen) serving the connection's bound tags to the master of a
// CAN bus.
//
//	canopen:socketcan://can0?node-id=10
//
// Options:
//
//   - node-id: the device's own address, 1 to 127. Needed.
//   - heartbeat-interval-ms: the heartbeat until the master sets another,
//     1000 by default, 0 for none (node guarding then works).
//   - pdo-interval-ms: how often a transmit PDO is sent when nothing
//     changes, 1000 by default, 0 for only on a change.
//   - pdo-inhibit-ms: the least time between two of the same transmit PDO,
//     10 by default, 0 for none.
//   - auto-start: true for a device that starts by itself, for a bus whose
//     master sends no NMT start.
//   - vendor-id, product-code, revision, serial-number: the identity object
//     (0x1018), 0 by default. CiA gives out the vendor ids.
//
// A binding's address is an object, its type, and the PDO that carries it:
//
//	0x2000/1:UNSIGNED16           by SDO
//	0x2000/1:UNSIGNED16@TPDO1     sent to the master in transmit PDO 1
//	0x2100/1:BOOLEAN@RPDO1        written by the master in receive PDO 1
//
// An Output binding is read only; an InOut binding the master may write, by
// SDO or in a receive PDO. A TIME is served in milliseconds. The bus speed
// is the network interface's, set by the system.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	canserver "github.com/apache/plc4x/plc4go/pkg/server/canopen"
	"github.com/apache/plc4x/plc4go/spi/transports"
	"github.com/apache/plc4x/plc4go/spi/transports/socketcan"
	"github.com/apache/plc4x/plc4go/spi/transports/virtualcan"
)

// canopenServer is a CANopen device connection.
type canopenServer struct {
	bus  func() transports.TransportInstance
	port string
	srv  *canserver.Server
}

var canopenAddress = regexp.MustCompile(`^(0[xX][0-9a-fA-F]+|\d+)/(0[xX][0-9a-fA-F]+|\d+):(\w+)(?:@(TPDO|RPDO)([1-4]))?$`)

// parseCANopenObject reads a server binding's address.
func parseCANopenObject(address string) (canserver.Object, error) {
	m := canopenAddress.FindStringSubmatch(strings.TrimSpace(address))
	if m == nil {
		return canserver.Object{}, fmt.Errorf("address %q: want an object, its type and perhaps a PDO, e.g. 0x2000/1:UNSIGNED16@TPDO1", address)
	}
	index, err := parseNumber(m[1], 16)
	if err != nil {
		return canserver.Object{}, fmt.Errorf("address %q: the index is 0x2000 to 0xBFFF", address)
	}
	sub, err := parseNumber(m[2], 8)
	if err != nil {
		return canserver.Object{}, fmt.Errorf("address %q: the sub-index is 0 to 254", address)
	}
	o := canserver.Object{Index: uint16(index), Sub: uint8(sub), Type: canserver.Type(m[3])} // #nosec G115 -- parsed with this many bits
	if m[4] != "" {
		n := int(m[5][0] - '0')
		if m[4] == "TPDO" {
			o.TPDO = n
		} else {
			o.RPDO = n
		}
	}
	return o, nil
}

// parseNumber reads a decimal or 0x number of at most bits.
func parseNumber(text string, bits int) (uint64, error) {
	if len(text) > 2 && strings.EqualFold(text[:2], "0x") {
		return strconv.ParseUint(text[2:], 16, bits)
	}
	return strconv.ParseUint(text, 10, bits)
}

// newCANopenServer reads a CANopen server connection: its URL and bindings.
func newCANopenServer(c *Connector, conn Connection) (*canopenServer, error) {
	fail := func(err error) (*canopenServer, error) {
		return nil, fmt.Errorf("plc4x: server %q: %w", conn.Name, err)
	}
	rest := conn.URL[len("canopen:"):]
	if strings.HasPrefix(rest, "//") {
		rest = "socketcan:" + rest // "canopen://can0" names the default transport
	}
	u, err := url.Parse(rest)
	if err != nil {
		return fail(err)
	}
	s := &canopenServer{port: u.Host}
	if s.port == "" {
		return fail(errors.New("no CAN interface in the URL (canopen:socketcan://can0?node-id=10)"))
	}
	switch u.Scheme {
	case "socketcan":
		s.bus = func() transports.TransportInstance {
			return socketcan.NewTransportInstance(s.port, socketcan.NewTransport())
		}
	case "virtualcan":
		s.bus = func() transports.TransportInstance { return virtualcan.NewTransportInstance(s.port) }
	default:
		return fail(fmt.Errorf("a CANopen server is on socketcan (or virtualcan), not %q", u.Scheme))
	}

	q := u.Query()
	number := func(name string, bits int, def uint64) uint64 {
		text := strings.TrimSpace(q.Get(name))
		if text == "" {
			return def
		}
		n, e := parseNumber(text, bits)
		if e != nil && err == nil {
			err = fmt.Errorf("%s %q: a whole number of %d bits", name, text, bits)
		}
		return n
	}
	millis := func(name string, def uint64) time.Duration {
		return time.Duration(number(name, 16, def)) * time.Millisecond // #nosec G115 -- parsed with 16 bits
	}
	cfg := canserver.Config{
		NodeID:      uint8(number("node-id", 8, 0)), // #nosec G115 -- parsed with this many bits
		Name:        conn.Name,
		Vendor:      uint32(number("vendor-id", 32, 0)),     // #nosec G115 -- parsed with this many bits
		Product:     uint32(number("product-code", 32, 0)),  // #nosec G115 -- parsed with this many bits
		Revision:    uint32(number("revision", 32, 0)),      // #nosec G115 -- parsed with this many bits
		Serial:      uint32(number("serial-number", 32, 0)), // #nosec G115 -- parsed with this many bits
		Heartbeat:   millis("heartbeat-interval-ms", 1000),
		EventTimer:  millis("pdo-interval-ms", 1000),
		InhibitTime: millis("pdo-inhibit-ms", 10),
		OnError:     func(err error) { c.record(conn.Name, nil, err) },
		OnRead: func(string) {
			c.record(conn.Name, func(st *Status) { st.Reads++; st.LastRead = time.Now() }, nil)
		},
	}
	if v := q.Get("auto-start"); v != "" && err == nil {
		if cfg.AutoStart, err = strconv.ParseBool(v); err != nil {
			err = fmt.Errorf("auto-start %q: true or false", v)
		}
	}
	if err == nil && (cfg.NodeID < 1 || cfg.NodeID > 127) {
		err = errors.New("node-id: the device's own address, 1 to 127")
	}
	if err != nil {
		return fail(err)
	}

	src := &canopenSource{c: c, name: conn.Name, objects: map[string]canopenObject{}}
	for i, b := range conn.Bindings {
		o, err := parseCANopenObject(b.Address)
		if err != nil {
			return fail(fmt.Errorf("tag %q: %w", b.Tag, err))
		}
		// A tag may be served as two objects of different types, so the
		// source is asked by the binding, not by the tag.
		o.Tag = strconv.Itoa(i)
		o.Name = b.Tag
		o.Writable = b.Direction == InOut
		if o.RPDO != 0 && !o.Writable {
			return fail(fmt.Errorf("tag %q: the master writes what is in a receive PDO: the point must be writable", b.Tag))
		}
		src.objects[o.Tag] = canopenObject{b.Tag, o.Type}
		cfg.Objects = append(cfg.Objects, o)
	}
	cfg.Source = src
	if s.srv, err = canserver.New(cfg); err != nil {
		return fail(err)
	}
	return s, nil
}

// serveCANopen is the device on its bus until ctx ends or the bus fails.
func (c *Connector) serveCANopen(ctx context.Context, cs *connState) error {
	bus := cs.server.canopen.bus()
	if err := bus.Connect(ctx); err != nil {
		return fmt.Errorf("open %s: %w", cs.server.canopen.port, err)
	}
	c.record(cs.Name, func(st *Status) { st.Connected = true }, nil)
	return cs.server.canopen.srv.Serve(ctx, bus)
}

// CANopenEDS is the electronic data sheet of a CANopen server connection:
// the file the master's configuration tool reads to know the device.
func CANopenEDS(conn Connection) (string, error) {
	if ProtocolOf(conn.URL) != "canopen" {
		return "", fmt.Errorf("plc4x: %q is not a CANopen server", conn.Name)
	}
	s, err := newCANopenServer(&Connector{}, conn)
	if err != nil {
		return "", err
	}
	return s.srv.EDS(time.Now()), nil
}

// canopenSource serves the tag database to the CANopen device.
type canopenSource struct {
	c       *Connector
	name    string
	objects map[string]canopenObject
}

type canopenObject struct {
	tag      string
	dataType canserver.Type
}

func (s *canopenSource) Read(key string) (any, bool) {
	o := s.objects[key]
	value, err := s.c.db.GetTagValue(o.tag)
	if err != nil || value == nil {
		return nil, false
	}
	rv := reflect.ValueOf(value)
	switch {
	case o.dataType == canserver.BOOLEAN:
		return asBool(value), true
	case rv.Kind() == reflect.Bool:
		if rv.Bool() {
			return 1, true
		}
		return 0, true
	case rv.Type() == timeTIME:
		return rv.Int() / int64(time.Millisecond), true
	}
	return value, true
}

func (s *canopenSource) Write(key, from string, value any) error {
	tag := s.objects[key].tag
	current, err := s.c.db.GetTagValue(tag)
	if err != nil {
		return err
	}
	if current == nil {
		return errors.New("the tag has no value to take its type from")
	}
	v, err := canopenIn(value, reflect.TypeOf(current))
	if err != nil {
		return err
	}
	if from != "SDO" && reflect.DeepEqual(v, current) {
		return nil // a master sends its PDOs over and over: only a change is a write
	}
	if s.c.serverSet(s.name, from, []pending{{tag, v}}) != 0 {
		return fmt.Errorf("write %s failed", tag)
	}
	return nil
}

// canopenIn is a value the master wrote as the tag's type: a number the type
// can hold, any number other than zero as true.
func canopenIn(value any, want reflect.Type) (any, error) {
	in, out := reflect.ValueOf(value), reflect.New(want).Elem()
	fail := func() (any, error) { return nil, fmt.Errorf("%v does not fit a %s", value, want) }
	if want == timeTIME {
		ms, err := canopenIn(value, reflect.TypeFor[int64]())
		if err != nil || ms.(int64) > math.MaxInt64/int64(time.Millisecond) || ms.(int64) < math.MinInt64/int64(time.Millisecond) {
			return fail()
		}
		out.SetInt(ms.(int64) * int64(time.Millisecond))
		return out.Interface(), nil
	}
	if in.Kind() == reflect.Bool && out.Kind() != reflect.Bool {
		n := 0
		if in.Bool() {
			n = 1
		}
		in = reflect.ValueOf(n)
	}
	switch {
	case out.Kind() == reflect.Bool:
		out.SetBool(asBool(value))
	case out.Kind() == reflect.String:
		if in.Kind() == reflect.Slice {
			in = reflect.ValueOf(string(in.Bytes()))
		}
		if in.Kind() != reflect.String {
			return fail()
		}
		out.SetString(in.String())
	case out.CanInt():
		var n int64
		switch {
		case in.CanInt():
			n = in.Int()
		case in.CanUint() && in.Uint() <= math.MaxInt64:
			n = int64(in.Uint()) // #nosec G115 -- at most MaxInt64, checked above
		case in.CanFloat() && math.Abs(in.Float()) < 1<<63:
			n = int64(math.Round(in.Float()))
		default:
			return fail()
		}
		if out.OverflowInt(n) {
			return fail()
		}
		out.SetInt(n)
	case out.CanUint():
		var n uint64
		switch {
		case in.CanUint():
			n = in.Uint()
		case in.CanInt() && in.Int() >= 0:
			n = uint64(in.Int()) // #nosec G115 -- not negative, checked above
		case in.CanFloat() && in.Float() > -0.5 && in.Float() < 1<<64:
			n = uint64(math.Max(0, math.Round(in.Float())))
		default:
			return fail()
		}
		if out.OverflowUint(n) {
			return fail()
		}
		out.SetUint(n)
	case out.CanFloat():
		switch {
		case in.CanFloat():
			out.SetFloat(in.Float())
		case in.CanInt():
			out.SetFloat(float64(in.Int()))
		case in.CanUint():
			out.SetFloat(float64(in.Uint()))
		default:
			return fail()
		}
	default:
		return fail()
	}
	return out.Interface(), nil
}
