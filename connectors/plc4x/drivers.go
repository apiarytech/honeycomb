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
	"fmt"
	"slices"
	"strings"
	"sync"

	plc4go "github.com/apache/plc4x/plc4go/pkg/api"
	"github.com/apache/plc4x/plc4go/pkg/api/config"
	"github.com/apache/plc4x/plc4go/pkg/api/drivers"
	"github.com/apache/plc4x/plc4go/pkg/api/drivers/ccsds"
)

// registerFunc registers one PLC4X driver, and the transports it needs, with
// a driver manager.
type registerFunc func(plc4go.PlcDriverManager, ...config.WithOption) plc4go.PlcDriver

var allDrivers = []registerFunc{
	drivers.RegisterAbEthDriver, drivers.RegisterAdsDriver, drivers.RegisterBacnetDriver,
	drivers.RegisterCanopenDriver, ccsds.Register, drivers.RegisterCBusDriver, drivers.RegisterEipDriver, drivers.RegisterLogixDriver,
	drivers.RegisterFirmataDriver, drivers.RegisterGenericCanDriver, drivers.RegisterIec608705104Driver, drivers.RegisterKnxDriver,
	drivers.RegisterModbusTcpDriver, drivers.RegisterModbusRtuDriver, drivers.RegisterModbusAsciiDriver,
	drivers.RegisterOpcuaDriver, drivers.RegisterProfinetDriver, drivers.RegisterS7Driver, drivers.RegisterSlmpDriver, drivers.RegisterUmasDriver,
}

var (
	byProtocolOnce sync.Once
	byProtocol     map[string]registerFunc
)

// protocols maps each PLC4X protocol code (the URL scheme, e.g. "modbus-tcp")
// to the function that registers its driver. The codes come from the drivers
// themselves, registered once with a throwaway manager.
func protocols() map[string]registerFunc {
	byProtocolOnce.Do(func() {
		byProtocol = map[string]registerFunc{}
		for _, register := range allDrivers {
			byProtocol[register(plc4go.NewPlcDriverManager()).GetProtocolCode()] = register
		}
	})
	return byProtocol
}

// KnownProtocols returns the protocol codes PLC4X provides and those the
// connector serves with its own code (DNP3), sorted.
func KnownProtocols() []string {
	var out []string
	for code := range protocols() {
		out = append(out, code)
	}
	for code := range ownProtocols {
		out = append(out, code)
	}
	slices.Sort(out)
	return out
}

// ProtocolOf returns the protocol code of a PLC4X connection string: the part
// before the first ':' ("modbus-tcp" in "modbus-tcp://10.0.0.5:502", "opcua"
// in "opcua:tcp://host:4840").
func ProtocolOf(url string) string {
	code, _, _ := strings.Cut(url, ":")
	return strings.ToLower(code)
}

// Protocols returns the protocol codes the connections use, sorted and
// without repeats.
func Protocols(connections []Connection) []string {
	var out []string
	for _, c := range connections {
		out = append(out, ProtocolOf(c.URL))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// NewDriverManagerFor returns a PLC4X driver manager with only the drivers
// for the given protocol codes (and their transports) registered. A device
// can then reach no other protocol's code. Unknown codes are an error.
func NewDriverManagerFor(codes ...string) (plc4go.PlcDriverManager, error) {
	m := plc4go.NewPlcDriverManager()
	if err := registerDrivers(m, codes...); err != nil {
		return nil, err
	}
	return m, nil
}

// registerDrivers registers the drivers of the given protocol codes in m.
func registerDrivers(m plc4go.PlcDriverManager, codes ...string) error {
	known := protocols()
	for _, code := range codes {
		register, ok := known[strings.ToLower(code)]
		if !ok && ownProtocols[strings.ToLower(code)] {
			return fmt.Errorf("plc4x: %s is served by the connector itself: a server connection (dnp3://0.0.0.0:20000); a %s client is not built yet", code, code)
		}
		if !ok {
			return fmt.Errorf("plc4x: unknown protocol %q (known: %s)", code, strings.Join(KnownProtocols(), ", "))
		}
		register(m)
	}
	return nil
}

// NewDriverManager returns a PLC4X driver manager with every PLC4X driver
// registered. Prefer NewDriverManagerFor: New registers only the drivers its
// connections use.
func NewDriverManager() plc4go.PlcDriverManager {
	m := plc4go.NewPlcDriverManager()
	for _, register := range allDrivers {
		register(m)
	}
	return m
}
