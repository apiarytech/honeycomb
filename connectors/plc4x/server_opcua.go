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

// An OPC UA server connection: the PLC4X fork's OPC UA server (plc4go
// pkg/server/opcua) serving the connection's bound tags.
//
//	opcua:tcp://0.0.0.0:4840?security=none,sign-encrypt&pki=/var/lib/x/opcua&users=/var/lib/x/opcua/users
//
// Options:
//
//   - security: the endpoints, a comma list of none, sign and sign-encrypt
//     (Basic256Sha256). Default none, and none,sign-encrypt with pki.
//   - pki: the directory of the server's certificate, made on the first
//     start, and of the client certificates it trusts (trusted/) or has
//     refused (rejected/). Needed for sign and sign-encrypt.
//   - anonymous: read (default), write or off: what a client that logs in
//     without a user name may do.
//   - users: the users file, a line a user, "name:hash" or
//     "name:hash:read" (OPCUAPasswordHash). A password is taken only on a
//     sign-encrypt endpoint.
//   - interface, read-only-interfaces: as the other TCP servers.
//
// A binding's address is its variable's NodeId in namespace 1: "Level" for
// ns=1;s=Level, or "ns=1;i=7". Output bindings
// read only; InOut bindings may be written by a client whose user may
// write, from an interface that is not read only.

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"reflect"
	"strings"
	"time"

	uaserver "github.com/apache/plc4x/plc4go/pkg/server/opcua"
	"github.com/apiarytech/honeycomb"
	plc "github.com/apiarytech/royaljelly/iec"
)

// opcuaServer is an OPC UA server connection.
type opcuaServer struct {
	listen   string
	iface    string
	readOnly []string
	srv      *uaserver.Server
}

// opcuaURL reads an OPC UA server URL, "opcua:tcp://host:port" (the PLC4X
// form) or "opcua://host:port".
func opcuaURL(raw string) (*url.URL, error) {
	rest := strings.TrimPrefix(raw, "opcua:")
	rest = strings.TrimPrefix(rest, "tcp:")
	rest = strings.TrimPrefix(rest, "//")
	return url.Parse("opcua://" + rest)
}

// newOPCUAServer reads an OPC UA server connection: its URL and bindings.
func newOPCUAServer(c *Connector, conn Connection) (*opcuaServer, error) {
	fail := func(err error) (*opcuaServer, error) { return nil, fmt.Errorf("plc4x: server %q: %w", conn.Name, err) }
	u, err := opcuaURL(conn.URL)
	if err != nil {
		return fail(err)
	}
	port := u.Port()
	if port == "" {
		port = "4840"
	}
	s := &opcuaServer{listen: net.JoinHostPort(u.Hostname(), port)}
	q := u.Query()
	s.readOnly = readOnlyInterfaces(q)
	if s.iface, err = listenInterface(q); err != nil {
		return fail(err)
	}
	cfg := uaserver.Config{
		Name:       conn.Name,
		Source:     opcuaSource{c, conn.Name},
		PKIDir:     strings.TrimSpace(q.Get("pki")),
		UsersFile:  strings.TrimSpace(q.Get("users")),
		MayWrite:   func(local net.Addr) bool { return writesFromReadOnly(s.readOnly, local) },
		MaxClients: maxTCPClients,
		OnError: func(err error) {
			c.record(conn.Name, nil, err)
		},
		OnRead: func() {
			c.record(conn.Name, func(st *Status) { st.Reads++; st.LastRead = time.Now() }, nil)
		},
	}
	if v := strings.TrimSpace(q.Get("security")); v != "" {
		for _, m := range strings.Split(v, ",") {
			switch strings.TrimSpace(m) {
			case "none":
				cfg.Security = append(cfg.Security, uaserver.SecurityNone)
			case "sign":
				cfg.Security = append(cfg.Security, uaserver.SecuritySign)
			case "sign-encrypt":
				cfg.Security = append(cfg.Security, uaserver.SecuritySignAndEncrypt)
			default:
				return fail(fmt.Errorf("security %q: none, sign or sign-encrypt", m))
			}
		}
	}
	switch a := strings.TrimSpace(q.Get("anonymous")); a {
	case "", "read":
		cfg.Anonymous = uaserver.AccessRead
	case "write":
		cfg.Anonymous = uaserver.AccessWrite
	case "off":
		cfg.Anonymous = uaserver.AccessNone
	default:
		return fail(fmt.Errorf("anonymous %q: read, write or off", a))
	}
	for _, b := range conn.Bindings {
		v := uaserver.Variable{Tag: b.Tag, NodeID: b.Address, Writable: b.Direction == InOut}
		if t, ok := c.db.GetTag(b.Tag); ok {
			v.Description = t.Description
		}
		cfg.Variables = append(cfg.Variables, v)
	}
	if s.srv, err = uaserver.New(cfg); err != nil {
		return fail(err)
	}
	return s, nil
}

// serveOPCUA listens and serves OPC UA clients until ctx ends or the
// listener fails.
func (c *Connector) serveOPCUA(ctx context.Context, cs *connState) error {
	s := cs.server.opcua
	ln, err := listenOn(ctx, s.listen, s.iface)
	if err != nil {
		return err
	}
	c.record(cs.Name, func(st *Status) { st.Connected = true }, nil)
	return s.srv.Serve(ctx, ln)
}

// OPCUAPasswordHash hashes a password for an OPC UA server's users file.
func OPCUAPasswordHash(password string) (string, error) { return uaserver.HashPassword(password) }

// opcuaSource serves the tag database to the OPC UA server: a TIME as a
// time.Duration, other values as they are.
type opcuaSource struct {
	c    *Connector
	name string
}

var timeTIME = reflect.TypeFor[plc.TIME]()

func (o opcuaSource) Read(tag string) (uaserver.Value, bool) {
	t, ok := o.c.db.GetTag(tag)
	if !ok {
		return uaserver.Value{}, false
	}
	// The value served is the one the tag database gives, the forced one
	// while a force is on, as the other servers serve it; quality and time
	// are the tag's own.
	value := t.Value
	if cur, err := o.c.db.GetTagValue(tag); err == nil {
		value = cur
	}
	v := uaserver.Value{Value: opcuaOut(value), Time: t.Timestamp}
	switch t.Quality {
	case honeycomb.QualityGood:
		v.Quality = uaserver.QualityGood
	case honeycomb.QualityUnknown:
		// A tag nothing has written yet holds its initial value, served as
		// Good, as the IEC 60870-5-104 and DNP3 servers serve it.
		if value != nil {
			v.Quality = uaserver.QualityGood
		}
	case honeycomb.QualityUncertain:
		v.Quality = uaserver.QualityUncertain
	case honeycomb.QualityBad:
		v.Quality = uaserver.QualityBad
	}
	return v, true
}

func (o opcuaSource) Write(tag, from string, value any) error {
	cur, err := o.c.db.GetTagValue(tag)
	if err != nil {
		return err
	}
	if cur != nil {
		value = opcuaIn(value, reflect.TypeOf(cur))
	}
	if o.c.serverSet(o.name, from, []pending{{tag, value}}) != 0 {
		return fmt.Errorf("write %s failed", tag)
	}
	return nil
}

// opcuaIn converts a written value to the tag's type where the server's
// differs: a time.Duration (or array of them) back to a TIME.
func opcuaIn(value any, want reflect.Type) any {
	in := reflect.ValueOf(value)
	switch {
	case in.Type() == want:
		return value
	case in.CanConvert(want) && in.Kind() != reflect.Slice:
		return in.Convert(want).Interface()
	case in.Kind() == reflect.Slice && want.Kind() == reflect.Slice && in.Type().Elem().ConvertibleTo(want.Elem()):
		out := reflect.MakeSlice(want, in.Len(), in.Len())
		for i := range in.Len() {
			out.Index(i).Set(in.Index(i).Convert(want.Elem()))
		}
		return out.Interface()
	}
	return value
}

// opcuaOut is a tag value as the server takes it: a TIME, or array of TIME,
// as time.Duration.
func opcuaOut(v any) any {
	if v == nil {
		return nil
	}
	rv := reflect.ValueOf(v)
	switch {
	case rv.Type() == timeTIME:
		return time.Duration(rv.Int())
	case (rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array) && rv.Type().Elem() == timeTIME:
		out := make([]time.Duration, rv.Len())
		for i := range out {
			out[i] = time.Duration(rv.Index(i).Int())
		}
		return out
	}
	return v
}
