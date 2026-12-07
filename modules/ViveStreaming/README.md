# ViveStreaming Module

A Go implementation of [ViveStreamingFaceTrackingModule](https://github.com/ViveSoftware/ViveStreamingFaceTrackingModule) for VIVE Focus Vision, VIVE XR Elite and VIVE Focus 3 streamed through VIVE Hub or VIVE Business Streaming. Windows x64 only.

## Requirements

- VIVE Business Streaming 1.15.5 or VIVE Hub 1.6.6 or later
- Microsoft Visual C++ Redistributable (x64), which `VS_PC_SDK.dll` needs
- "Streaming avatar data to VRChat via OSC" turned on in the VIVE Hub console

## How it works

The module is a module archive (`ViveStreaming.windows.amd64.vfgmodf`) that ships HTC's VIVE Streaming PC SDK (`bundle/windows_amd64`) next to the program, which loads it from its own folder. Once the server reports a streaming headset, it starts face tracking and retries up to five times while neither the eye nor the lip tracker delivers data. When the headset disconnects, face tracking stops and the retries start over on the next connection.

## Differences from upstream

- Upstream throws, and skips the rest of the frame, when a data string is one value shorter than the indexes it reads. This module ignores the short part instead.
- After the retries run out, upstream starts again on "Toggle Tracking". This module has no such toggle; reload the module instead.

## License

`bundle/windows_amd64/*.dll` (VIVE Streaming PC SDK) and `vbs_xre.png` are HTC's work, redistributed unchanged under the license in [LICENSE](LICENSE). The Go code is a port of HTC's source and keeps its copyright notice and conditions as that license requires.

© 2024 HTC Corporation. All Rights Reserved. VIVE is a trademark of HTC Corporation. This project is not affiliated with or endorsed by HTC.
