package main

import (
	"encoding/binary"
	"math"
)

// Tracking datagrams sent to UDP port 9030 (little endian, read by offset).
//
// BridgeSplit (PicoFacialBridge 0.3.0+) starts every datagram with a 19-byte
// header: tag ('E', 'A', 'F' or 'X'), channel mask, validity flags, int64
// epoch and int64 source timestamp. E carries native eye data, A the 19
// eye-region shapes, F the 33 other shapes (mask 2) or all 52 (mask 3). X
// is A or the 52-shape F followed by an extension with per-eye quality
// states (v1, 16 bytes) and per-group clocks (v2, 36 bytes).
//
// DaemonLegacy536 (PicoFacialDataDaemon) is one fixed 536-byte datagram
// with a face section followed by an eye section.

type protocol int

const (
	protoNone protocol = iota
	protoSplit
	protoLegacy
)

func (p protocol) String() string {
	switch p {
	case protoSplit:
		return "BridgeSplit"
	case protoLegacy:
		return "DaemonLegacy536"
	}
	return "unlocked"
}

const (
	maskEye  = 1
	maskFace = 2

	groupLeft  = 1
	groupRight = 2
	groupMouth = 4

	splitHeaderLen = 19
	splitEyeLen    = 83
	splitAuxLen    = splitHeaderLen + len(eyeShapes)*4  // 95
	splitFaceLen   = splitHeaderLen + 33*4              // 151
	splitFullLen   = splitHeaderLen + int(shapeCount)*4 // 227
	extensionV1Len = 16
	extensionV2Len = 36
	legacyLen      = 536

	// Eye status bits.
	statusCombinedGaze = 0x002
	statusOpenness     = 0x004
	statusGaze         = 0x100
	statusPupil        = 0x800
	statusKnown        = statusCombinedGaze | statusOpenness | statusGaze | statusPupil
)

// independentEyes is the extension of an X packet. A state is -1 (unknown),
// 0 (unusable) or 1 (usable).
type independentEyes struct {
	rightInnerUp          float32
	leftState, rightState int32
	version               int32
	// updated says which groups (groupLeft, groupRight, groupMouth) this
	// packet updates. Timestamps are 0 when the sender gave none.
	updated          uint32
	mouthTS, rightTS uint64
}

// rawFace is a decoded set of expression shapes.
type rawFace struct {
	values              [shapeCount]float32
	present             [shapeCount]bool
	eyeValid, faceValid bool
	// timestamp is the source clock, 0 when the sender gave none.
	timestamp uint64
	indep     *independentEyes
	// eyeDisabled hides the eye-region shapes.
	eyeDisabled bool
}

// has reports whether s carries a usable value.
func (f *rawFace) has(s shape) bool {
	if !f.present[s] {
		return false
	}
	if isEyeShape[s] {
		return f.eyeAvailable(isLeftEyeShape[s])
	}
	return f.faceValid
}

// eyeAvailable reports whether the eye-region shapes of one side are
// usable. X packets carry a quality state per eye; the others share one bit.
func (f *rawFace) eyeAvailable(left bool) bool {
	if f.eyeDisabled {
		return false
	}
	if f.indep == nil {
		return f.eyeValid
	}
	if left {
		return f.indep.leftState != 0
	}
	return f.indep.rightState != 0
}

// innerBrow returns the inner brow raise of one side. Only X packets carry
// a separate value for the right side.
func (f *rawFace) innerBrow(left bool) (float32, bool) {
	if !left && f.indep != nil {
		return f.indep.rightInnerUp, f.eyeAvailable(false)
	}
	return f.values[browInnerUp], f.has(browInnerUp)
}

// withValidity returns a copy limited to the enabled groups.
func (f *rawFace) withValidity(eye, face bool) *rawFace {
	c := *f
	c.eyeValid = f.eyeValid && eye
	c.faceValid = f.faceValid && face
	c.eyeDisabled = f.eyeDisabled || !eye
	return &c
}

// eyeObservation returns the part of a grouped X packet that belongs to one eye.
func (f *rawFace) eyeObservation(left bool) *rawFace {
	c := *f
	indep := *f.indep
	if left {
		indep.rightState = 0
	} else {
		indep.leftState = 0
		c.timestamp = indep.rightTS
	}
	c.indep = &indep
	c.faceValid = false
	return &c
}

// mouthObservation returns the non-eye part of a grouped X packet.
func (f *rawFace) mouthObservation() *rawFace {
	c := *f
	c.timestamp = f.indep.mouthTS
	c.indep = nil
	c.eyeValid = false
	c.eyeDisabled = true
	return &c
}

// usable reports whether any shape carries a usable value.
func (f *rawFace) usable() bool {
	for s := shape(0); s < shapeCount; s++ {
		if f.has(s) {
			return true
		}
	}
	return false
}

// nativeEye is one eye of the headset's eye tracker. Only the pupil
// diameter drives the output; the rest tells whether the packet is usable.
type nativeEye struct {
	gazeValid, opennessValid, pupilValid bool
	pupilMM                              float32
}

// rawEye is a decoded native eye sample.
type rawEye struct {
	left, right   nativeEye
	combinedValid bool
	timestamp     uint64
}

func (e *rawEye) usable() bool {
	return e.combinedValid || e.left.usable() || e.right.usable()
}

func (e nativeEye) usable() bool { return e.gazeValid || e.opennessValid || e.pupilValid }

// packet is a decoded tracking datagram.
type packet struct {
	protocol protocol
	eye      *rawEye
	face     *rawFace
	// epoch and mask are set for BridgeSplit packets.
	epoch uint64
	mask  int
}

func (p *packet) usable() bool {
	return p.eye != nil && p.eye.usable() || p.face != nil && p.face.usable()
}

func decodePacket(data []byte) (*packet, bool) {
	if p, ok := decodeSplit(data); ok {
		return p, true
	}
	return decodeLegacy(data)
}

func decodeSplit(data []byte) (*packet, bool) {
	if len(data) < splitHeaderLen {
		return nil, false
	}
	tag := data[0]
	if tag != 'E' && tag != 'F' && tag != 'A' && tag != 'X' {
		return nil, false
	}
	mask, flags := int(data[1]), int(data[2])
	epoch := readTimestamp(data, 3)
	timestamp := readTimestamp(data, 11)
	if mask < 1 || mask > 3 || flags&^mask != 0 || epoch == 0 {
		return nil, false
	}

	if tag == 'E' {
		if len(data) != splitEyeLen || mask&maskEye == 0 || flags != 0 || timestamp == 0 {
			return nil, false
		}
		for i := 19; i < 31; i += 4 {
			if binary.LittleEndian.Uint32(data[i:])&^statusKnown != 0 {
				return nil, false
			}
		}
		for i := 31; i < len(data); i += 4 {
			if !finite(readFloat(data, i)) {
				return nil, false
			}
		}
		eye := readEye(data, 19, 31, 67, 75)
		eye.timestamp = timestamp
		return &packet{protocol: protoSplit, eye: eye, epoch: epoch, mask: mask}, true
	}

	independent := tag == 'X'
	if independent && mask == maskFace {
		return nil, false
	}
	// slots lists the shapes on the wire; nil means all 52 in slot order.
	var slots []shape
	count, want := int(shapeCount), splitFullLen
	switch {
	case tag == 'A' || independent && mask == maskEye:
		slots, count, want = eyeShapes[:], len(eyeShapes), splitAuxLen
		if mask != maskEye {
			return nil, false
		}
	case mask == maskFace:
		slots, count, want = faceShapes, len(faceShapes), splitFaceLen
	case mask&maskFace == 0:
		return nil, false
	}

	offset := splitHeaderLen + count*4
	var version int32
	if independent {
		if len(data) < offset+extensionV1Len {
			return nil, false
		}
		version = int32(binary.LittleEndian.Uint32(data[offset:]))
		switch version {
		case 1:
			want += extensionV1Len
		case 2:
			want += extensionV2Len
		default:
			return nil, false
		}
	}
	// Only a v2 extension may leave the header timestamp unset.
	if version != 2 && timestamp == 0 || len(data) != want {
		return nil, false
	}

	face := &rawFace{eyeValid: flags&maskEye != 0, faceValid: flags&maskFace != 0, timestamp: timestamp}
	for i := 0; i < count; i++ {
		v := readFloat(data, splitHeaderLen+i*4)
		if !finite(v) {
			return nil, false
		}
		s := shape(i)
		if slots != nil {
			s = slots[i]
		}
		face.values[s], face.present[s] = v, true
	}

	if independent {
		indep := &independentEyes{
			rightInnerUp: readFloat(data, offset+4),
			leftState:    int32(binary.LittleEndian.Uint32(data[offset+8:])),
			rightState:   int32(binary.LittleEndian.Uint32(data[offset+12:])),
			version:      version,
		}
		if !finite(indep.rightInnerUp) || indep.leftState < -1 || indep.leftState > 1 ||
			indep.rightState < -1 || indep.rightState > 1 {
			return nil, false
		}
		allowed := uint32(groupLeft | groupRight)
		if mask == maskEye|maskFace {
			allowed |= groupMouth
		}
		indep.updated = allowed
		if version == 2 {
			indep.updated = binary.LittleEndian.Uint32(data[offset+16:])
			mouth := int64(binary.LittleEndian.Uint64(data[offset+20:]))
			right := int64(binary.LittleEndian.Uint64(data[offset+28:]))
			left := int64(binary.LittleEndian.Uint64(data[11:]))
			if indep.updated&^allowed != 0 || mouth < 0 || right < 0 || left < 0 ||
				indep.updated&groupLeft != 0 && left == 0 ||
				indep.updated&groupRight != 0 && right == 0 ||
				indep.updated&groupMouth != 0 && mouth == 0 {
				return nil, false
			}
			indep.mouthTS, indep.rightTS = uint64(mouth), uint64(right)
		}
		face.indep = indep
	}
	return &packet{protocol: protoSplit, face: face, epoch: epoch, mask: mask}, true
}

func decodeLegacy(data []byte) (*packet, bool) {
	if len(data) != legacyLen {
		return nil, false
	}
	// 384-byte face section: timestamp, 72 shapes (only the first 52 are
	// mapped), then the eye and face validity floats.
	face := &rawFace{
		timestamp: readTimestamp(data, 0),
		eyeValid:  readFloat(data, 296) == 1,
		faceValid: readFloat(data, 300) == 1,
	}
	for s := shape(0); s < shapeCount; s++ {
		if v := readFloat(data, 8+int(s)*4); finite(v) {
			face.values[s], face.present[s] = v, true
		}
	}
	// 152-byte eye section. It has no source clock.
	return &packet{protocol: protoLegacy, eye: readEye(data, 384, 432, 468, 476), face: face}, true
}

// readEye decodes the eye fields shared by E packets and the legacy eye
// section: three status words, three gaze vectors, two openness values and
// two raw pupil values (tenths of a millimetre).
func readEye(data []byte, status, vectors, openness, pupil int) *rawEye {
	one := func(status, vector, openness, pupil int) nativeEye {
		bits := binary.LittleEndian.Uint32(data[status:])
		open := readFloat(data, openness)
		mm := readFloat(data, pupil) / 10
		e := nativeEye{
			gazeValid:     bits&statusGaze != 0 && finiteVector(data, vector),
			opennessValid: bits&statusOpenness != 0 && finite(open) && open >= 0 && open <= 1,
			pupilValid:    bits&statusPupil != 0 && finite(mm) && mm > 0,
		}
		if e.pupilValid {
			e.pupilMM = mm
		}
		return e
	}
	return &rawEye{
		left:          one(status, vectors, openness, pupil),
		right:         one(status+4, vectors+12, openness+4, pupil+4),
		combinedValid: binary.LittleEndian.Uint32(data[status+8:])&statusCombinedGaze != 0 && finiteVector(data, vectors+24),
	}
}

func readFloat(data []byte, offset int) float32 {
	return math.Float32frombits(binary.LittleEndian.Uint32(data[offset:]))
}

// readTimestamp reads a signed 64-bit clock; zero and negative values are
// not clocks and read as 0.
func readTimestamp(data []byte, offset int) uint64 {
	if v := int64(binary.LittleEndian.Uint64(data[offset:])); v > 0 {
		return uint64(v)
	}
	return 0
}

func finite(v float32) bool {
	return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
}

func finiteVector(data []byte, offset int) bool {
	return finite(readFloat(data, offset)) && finite(readFloat(data, offset+4)) && finite(readFloat(data, offset+8))
}
