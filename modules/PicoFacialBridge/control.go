package main

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
)

// Control messages are exact ASCII without a line terminator; only the
// heartbeat probe ends with a NUL byte.
var (
	msgDiscover = []byte("DISCOVER_DAEMON")
	msgPing     = []byte("MARCO\x00")
	msgPolo     = []byte("POLO")
	msgStop     = []byte("STOP")

	prefixMode   = []byte("PXR_MODE")
	prefixSubAck = []byte("PXR_SUB_ACK")
)

// capabilities is what the Bridge announced with PXR_MODE.
type capabilities struct {
	modeKnown bool
	enhanced  bool
	// independentPerEye means each eye is tracked on its own.
	independentPerEye bool
	plugin            string
}

func subscribeMessage(id string, mask int) []byte {
	return fmt.Appendf(nil, "PXR_SUB id=%s mask=%d", id, mask)
}

func printable(data []byte) bool {
	for _, b := range data {
		if b < 0x20 || b > 0x7E {
			return false
		}
	}
	return true
}

func lowerHex(s string) bool {
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// parseMode parses
//
//	PXR_MODE mode=<normal|enhance> rooted=<0|1> enhance=<0|1> gate=<0|1> plugin=<off|left|right|dual>
//
// It must carry exactly these five keys; anything else is rejected so that
// an unknown announcement never unlocks enhanced mode.
func parseMode(data []byte) (capabilities, bool) {
	if len(data) < 10 || len(data) > 256 || !printable(data) {
		return capabilities{}, false
	}
	tokens := strings.Fields(string(data))
	if len(tokens) == 0 || tokens[0] != "PXR_MODE" {
		return capabilities{}, false
	}
	fields := make(map[string]string, 5)
	for _, token := range tokens[1:] {
		key, value, ok := strings.Cut(token, "=")
		if _, dup := fields[key]; !ok || key == "" || value == "" || dup {
			return capabilities{}, false
		}
		fields[key] = value
	}
	flag := func(key string) (value, ok bool) {
		v := fields[key]
		return v == "1", v == "0" || v == "1"
	}
	mode := fields["mode"]
	rooted, ok1 := flag("rooted")
	module, ok2 := flag("enhance")
	gate, ok3 := flag("gate")
	plugin, ok4 := fields["plugin"]
	if len(fields) != 5 || mode != "normal" && mode != "enhance" || !ok1 || !ok2 || !ok3 || !ok4 {
		return capabilities{}, false
	}
	switch plugin {
	case "off", "left", "right", "dual":
	default:
		plugin = "off"
	}
	enhanced := mode == "enhance" && rooted && module && gate
	return capabilities{modeKnown: true, enhanced: enhanced, independentPerEye: enhanced && plugin == "dual", plugin: plugin}, true
}

// parseSubAck parses the 61-byte acknowledgement
//
//	PXR_SUB_ACK id=<16 hex> mask=<0..3> epoch=<16 hex>
//
// The epoch must be a positive signed 64-bit value.
func parseSubAck(data []byte) (id string, mask int, epoch uint64, ok bool) {
	if len(data) != 61 || !printable(data) {
		return "", 0, 0, false
	}
	text := string(data)
	if !strings.HasPrefix(text, "PXR_SUB_ACK id=") || text[31:37] != " mask=" || text[38:45] != " epoch=" ||
		text[37] < '0' || text[37] > '3' {
		return "", 0, 0, false
	}
	id = text[15:31]
	epochText := text[45:61]
	if !lowerHex(id) || !lowerHex(epochText) {
		return "", 0, 0, false
	}
	epoch, err := strconv.ParseUint(epochText, 16, 64)
	if err != nil || epoch == 0 || epoch > 1<<63-1 {
		return "", 0, 0, false
	}
	return id, int(text[37] - '0'), epoch, true
}

func isPing(data []byte) bool   { return bytes.Equal(data, msgPing) }
func isMode(data []byte) bool   { return bytes.HasPrefix(data, prefixMode) }
func isSubAck(data []byte) bool { return bytes.HasPrefix(data, prefixSubAck) }
