# PicoFacialBridge Module

The VRCFaceTrackingGO module for [PicoFacialBridge](https://github.com/WolalaQAQ/PicoFacialBridge), which streams the face and eye tracking of a PICO 4 Pro / Enterprise from the headset over UDP. It is a Go implementation of the Bridge support of [UnifiedPicoModule](https://github.com/WolalaQAQ/UnifiedPicoModule).

For PICO Connect and the Streaming Assistant, use the [VRCFTPicoModule](../VRCFTPicoModule) module instead.

## Usage

1. Start PicoFacialBridge on the headset.
2. Keep the headset and the PC on the same network and allow UDP port 9030 in the firewall.
3. Activate the module. It finds the headset by itself and subscribes to the tracking the host asks for.

Discovery uses multicast (`239.255.255.250:9030`). If the network does not pass it, open the module on the Modules page, enter the IP address of the headset in **Headset IP address** and reload the modules.

UDP is neither encrypted nor authenticated: use the module on a trusted local network only.

## Supported senders

| Sender | Format | Notes |
|---|---|---|
| PicoFacialBridge 0.3.0+ | `BridgeSplit` (`E`, `A`, `F`) | Channel subscription, measured pupil diameter |
| PicoFacialBridge 0.4.0+ with PicoET-Enhance | `BridgeSplit` (`X` v1 / v2) | Independent expressions per eye; an unusable eye holds its own last values |
| PicoFacialDataDaemon | `DaemonLegacy536` | Not verified on hardware |

Gaze comes from the `EyeLook` shapes and eyelid openness from `1 - EyeBlink`; the native eye data only supplies the measured pupil diameter. As in UnifiedPicoModule's default configuration, `EyeWide` is doubled and tracking values are held while the stream pauses.

## Differences from UnifiedPicoModule

- Only the Bridge source (UDP port 9030) is implemented.
- The only setting is the headset's IP address: the optional post-processing rules, eye gains and neutralising on timeout are not available.

## Credits

This module is a port of [WolalaQAQ/UnifiedPicoModule](https://github.com/WolalaQAQ/UnifiedPicoModule) (commit `7c766d8`), licensed under the MIT License. The code was rewritten in Go and adapted to the VRCFaceTrackingGO module interface; see [LICENSE](LICENSE) for the original license. The icon is UnifiedPicoModule's module icon.

PICO is a trademark of its respective owner. This project is not affiliated with or endorsed by PICO.
