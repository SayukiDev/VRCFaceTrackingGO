package main

// shape indexes the 52 expression slots of the PICO wire format.
type shape int

const (
	eyeLookDownL shape = iota
	noseSneerL
	eyeLookInL
	browInnerUp
	browDownR
	mouthClose
	mouthLowerDownR
	jawOpen
	mouthUpperUpR
	mouthShrugUpper
	mouthFunnel
	eyeLookInR
	eyeLookDownR
	noseSneerR
	mouthRollUpper
	jawRight
	browDownL
	mouthShrugLower
	mouthRollLower
	mouthSmileL
	mouthPressL
	mouthSmileR
	mouthPressR
	mouthDimpleR
	mouthLeft
	jawForward
	eyeSquintL
	mouthFrownL
	eyeBlinkL
	cheekSquintL
	browOuterUpL
	eyeLookUpL
	jawLeft
	mouthStretchL
	mouthPucker
	eyeLookUpR
	browOuterUpR
	cheekSquintR
	eyeBlinkR
	mouthUpperUpL
	mouthFrownR
	eyeSquintR
	mouthStretchR
	cheekPuff
	eyeLookOutL
	eyeLookOutR
	eyeWideR
	eyeWideL
	mouthRight
	mouthDimpleL
	mouthLowerDownL
	tongueOut

	shapeCount
)

// eyeShapes are the eye-region slots, in the wire order of an A packet.
// faceShapes are all the others, in the wire order of a 151-byte F packet.
var (
	eyeShapes = [...]shape{
		eyeLookDownL, eyeLookInL, browInnerUp, browDownR, eyeLookInR,
		eyeLookDownR, browDownL, eyeSquintL, eyeBlinkL, browOuterUpL,
		eyeLookUpL, eyeLookUpR, browOuterUpR, eyeBlinkR, eyeSquintR,
		eyeLookOutL, eyeLookOutR, eyeWideR, eyeWideL,
	}
	faceShapes = func() (out []shape) {
		for s := shape(0); s < shapeCount; s++ {
			if !isEyeShape[s] {
				out = append(out, s)
			}
		}
		return out
	}()

	isEyeShape = func() (out [shapeCount]bool) {
		for _, s := range eyeShapes {
			out[s] = true
		}
		return out
	}()
	isLeftEyeShape = func() (out [shapeCount]bool) {
		for _, s := range [...]shape{
			eyeLookDownL, eyeLookInL, browInnerUp, browDownL, eyeSquintL,
			eyeBlinkL, browOuterUpL, eyeLookUpL, eyeLookOutL, eyeWideL,
		} {
			out[s] = true
		}
		return out
	}()
)
