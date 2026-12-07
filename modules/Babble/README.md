# Babble Module

A Go implementation of [VRCFT-Babble](https://github.com/dfgHiatus/VRCFT-Babble), the mouth tracking module for [Project Babble](https://babble.diy).

## Setup

1. Set the OSC port of the Babble app to `8888`.
2. Activate this module.

The module listens on `127.0.0.1:8888`. To listen on another address or port, for example when the Babble app runs on another PC, open the module on the Modules page, change **Listen address** (an IPv4 address, such as `0.0.0.0`) and **Port**, then reload the modules. These settings replace `BabbleConfig.json` of the upstream module.

## Differences from upstream

Upstream sets only the first expression of an OSC address that maps to several (for example only `LipFunnelLowerLeft` of `/mouthFunnel`) and multiplies funnel and pucker by 4 and mouthLeft / mouthRight by 2 to make up for it. This module sets every mapped expression to the value as received.

## Credits

This module is a port of [dfgHiatus/VRCFT-Babble](https://github.com/dfgHiatus/VRCFT-Babble), Copyright (c) 2022 dfgHiatus, licensed under the MIT License; see [LICENSE](LICENSE). The module icon is taken from it unchanged.
