//go:build !(windows && amd64)

package main

import "errors"

// VS_PC_SDK is a 64 bit x86 Windows library. This stub keeps the package
// building elsewhere; metadata.json limits the module to Windows.
func loadSDK() (sdk, error) {
	return nil, errors.New("the VIVE Streaming SDK is only available on 64 bit x86 Windows")
}
