// Package params defines the OSC output parameters derived from tracking
// data and the logic that decides which of them are relevant for the
// currently loaded avatar.
package params

import (
	"strings"

	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"
)

// ValueType is the OSC argument type of a parameter.
type ValueType int

const (
	TypeUnknown ValueType = iota
	TypeBool
	TypeFloat
	TypeInt
	TypeString
)

// ValueTypeFromOSCTag maps an OSC type tag character.
func ValueTypeFromOSCTag(tag byte) ValueType {
	switch tag {
	case 'T', 'F':
		return TypeBool
	case 'f':
		return TypeFloat
	case 'i':
		return TypeInt
	case 's':
		return TypeString
	}
	return TypeUnknown
}

// Definition is a parameter exposed by the avatar, as read through
// OSCQuery.
type Definition struct {
	Address string
	Name    string
	Type    ValueType
}

// Message is a single OSC value ready to be sent. Value is one of bool,
// float32, int32 or string.
type Message struct {
	Address string
	Value   any
}

const (
	defaultPrefix        = "/avatar/parameters/"
	currentVersionPrefix = "v2/"
)

// Output is a leaf parameter that produces OSC messages.
type Output interface {
	Name() string
	Address() string
	Deprecated() bool
	// Process evaluates the parameter against data. ok is false when the
	// output has nothing to send this frame (e.g. a disabled condition).
	// Change detection is done by the sender.
	Process(data *tracking.TrackingData) (Message, bool)
}

// Parameter is a (possibly composite) parameter definition. Reset is called
// whenever a new avatar loads; it returns the outputs that are relevant for
// the avatar. When forceRelevant is set every output is relevant regardless
// of the avatar definition.
type Parameter interface {
	Reset(defs []Definition, forceRelevant bool) []Output
	Names() []string
}

// Kind says which tracking an output follows.
type Kind int

const (
	// KindExpression outputs follow expression tracking (shapes and head).
	KindExpression Kind = iota
	// KindEye outputs follow eye tracking.
	KindEye
	// KindStatus outputs report the tracking state itself.
	KindStatus
)

// KindOf returns the kind of o; outputs are KindExpression unless their
// parameter was marked otherwise.
func KindOf(o Output) Kind {
	if k, ok := o.(interface{ Kind() Kind }); ok {
		return k.Kind()
	}
	return KindExpression
}

// withKind marks every output of p as kind.
func withKind(p Parameter, kind Kind) Parameter { return kinded{p, kind} }

type kinded struct {
	Parameter
	kind Kind
}

func (k kinded) Reset(defs []Definition, forceRelevant bool) []Output {
	outputs := k.Parameter.Reset(defs, forceRelevant)
	for i, o := range outputs {
		outputs[i] = kindedOutput{o, k.kind}
	}
	return outputs
}

type kindedOutput struct {
	Output
	kind Kind
}

func (o kindedOutput) Kind() Kind { return o.kind }

// ResetAll resets every parameter and returns the flattened list of relevant
// outputs.
func ResetAll(all []Parameter, defs []Definition, forceRelevant bool) []Output {
	var outputs []Output
	for _, p := range all {
		outputs = append(outputs, p.Reset(defs, forceRelevant)...)
	}
	return outputs
}

func isDeprecatedName(name string) bool { return !strings.HasPrefix(name, currentVersionPrefix) }
