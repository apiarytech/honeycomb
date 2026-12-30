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

// A plain CAN frame (genericcan) holds several outputs, and a frame carries
// all of them: writing one alone would send the others as zero. So the
// outputs of one identifier are written in one request, which the driver
// sends as one frame, whenever one of them changes. Their safe values go the
// same way: an output without one keeps the value it has.

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	plc4go "github.com/apache/plc4x/plc4go/pkg/api"
)

// sharesFrames says whether outputs of the connection share frames.
func (cs *connState) sharesFrames() bool {
	return ProtocolOf(cs.URL) == "genericcan"
}

// frameOf is the CAN frame an address names, the same for every spelling of
// its identifier: "181" and "80000181" for the standard and the extended
// frame 0x181.
func frameOf(address string) string {
	id := strings.TrimSpace(address)
	if end := strings.IndexAny(id, "/:"); end >= 0 {
		id = id[:end]
	}
	base, digits := 10, id
	if len(id) > 2 && strings.EqualFold(id[:2], "0x") {
		base, digits = 16, id[2:]
	}
	n, err := strconv.ParseUint(digits, base, 32)
	if err != nil {
		return id // the driver refuses it
	}
	if n > 0x7FF || (base == 16 && len(digits) == 8) {
		n |= 1 << 31
	}
	return strconv.FormatUint(n, 16)
}

// frameOutputs is the connection's outputs by the frame they share, and the
// frames in the order of the bindings.
func (cs *connState) frameOutputs() (frames []string, outputs map[string][]Binding) {
	outputs = map[string][]Binding{}
	for _, b := range cs.Bindings {
		if !b.Direction.writes() {
			continue
		}
		f := frameOf(b.Address)
		if _, seen := outputs[f]; !seen {
			frames = append(frames, f)
		}
		outputs[f] = append(outputs[f], b)
	}
	return frames, outputs
}

// flushFrames is flushWrites for frames: it writes each frame with a pending
// output whose value differs from the one last sent.
func (c *Connector) flushFrames(ctx context.Context, plcConn plc4go.PlcConnection, cs *connState) error {
	due := map[string]bool{}
	for _, name := range cs.link.takePending() {
		due[frameOf(cs.byTag[name].Address)] = true
	}
	var errs []error
	frames, outputs := cs.frameOutputs()
	for _, f := range frames {
		if !due[f] {
			continue
		}
		var writes []safeWrite
		var snaps []string
		changed, failed := false, false
		for _, b := range outputs[f] {
			value, err := c.db.GetTagValue(b.Tag)
			if err == nil && value == nil {
				err = errors.New("no value yet, so its frame is not sent")
			}
			if err != nil {
				errs = append(errs, fmt.Errorf("output '%s': %w", b.Tag, err))
				failed = true
				break
			}
			snap := snapshot(value)
			changed = changed || cs.link.changed(b.Tag, snap)
			writes = append(writes, safeWrite{tag: b.Tag, address: b.Address, value: value})
			snaps = append(snaps, snap)
		}
		if failed || !changed {
			continue
		}
		if err := c.writeTogether(ctx, plcConn, cs, writes); err != nil {
			for _, w := range writes {
				cs.link.retry(w.tag)
			}
			errs = append(errs, fmt.Errorf("output %w", err))
			continue
		}
		for i, w := range writes {
			cs.link.written(w.tag, snaps[i])
		}
		c.record(cs.Name, func(s *Status) {
			s.LastWrite = time.Now()
			s.ErrorSince = time.Time{}
			s.Writes++
		}, nil)
	}
	return errors.Join(errs...)
}

// writeSafeFrames is writeSafe for frames: it writes each frame with an
// output that has a safe value.
func (c *Connector) writeSafeFrames(ctx context.Context, plcConn plc4go.PlcConnection, cs *connState) {
	safe := map[string]safeWrite{}
	for _, w := range cs.safe {
		safe[w.tag] = w
	}
	frames, outputs := cs.frameOutputs()
	for _, f := range frames {
		var writes []safeWrite
		hasSafe := false
		for _, b := range outputs[f] {
			if w, ok := safe[b.Tag]; ok {
				hasSafe = true
				writes = append(writes, w)
				continue
			}
			// Without a value the output was never sent; the frame goes
			// without it, its bits zero.
			if value, err := c.db.GetTagValue(b.Tag); err == nil && value != nil {
				writes = append(writes, safeWrite{tag: b.Tag, address: b.Address, value: value})
			}
		}
		if !hasSafe {
			continue
		}
		if err := c.writeTogether(ctx, plcConn, cs, writes); err != nil {
			c.record(cs.Name, nil, fmt.Errorf("safe values of CAN frame %s: %w", f, err))
			continue
		}
		c.record(cs.Name, func(s *Status) { s.LastWrite = time.Now(); s.Writes++ }, nil)
	}
}
