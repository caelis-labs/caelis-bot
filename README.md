<p align="center"><img src="internal/desktop/assets/app-icon.png" width="144" alt="Caelis Bot"></p>

# Caelis Bot

**A little companion on your desktop. An agent ready to help.**

[![Checks](https://github.com/caelis-labs/caelis-bot/actions/workflows/ci.yml/badge.svg)](https://github.com/caelis-labs/caelis-bot/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/caelis-labs/caelis-bot)](https://github.com/caelis-labs/caelis-bot/releases)
[![Code license](https://img.shields.io/badge/code-MITNC--1.0-red)](LICENSE)

[English](README.md) · [简体中文](README.zh-CN.md)

Caelis Bot is a personal desktop assistant with a movable 3D character. Chat with your local Caelis or Codex, share files, delegate background work, and keep an editable Markdown notebook. It stays in your menu bar or system tray; hiding the character does not stop work.

## Install

| Platform | Download | Guide |
| --- | --- | --- |
| macOS · Apple Silicon | [DMG](https://github.com/caelis-labs/caelis-bot/releases/latest) · signed and notarized | [Install](docs/release.md#macos) |
| Windows · x64 | [Setup / ZIP](https://github.com/caelis-labs/caelis-bot/releases) · unsigned | [Install](docs/release.md#windows) |
| Linux / WSL · amd64, arm64 | [Managed tar.gz](https://github.com/caelis-labs/caelis-bot/releases/latest) · signature verification, user service | [Install](docs/release.md#linux-headless) |

Verify the download using its `.sha256` file. Platforms publish independently; follow the guide for the matching package and channel.

## Get started

1. Open Caelis Bot and choose **Caelis or Codex**. Caelis is included; Codex uses your local installation and account.
2. Connect a model service or reuse an authenticated model to start chatting.
3. Click the character to chat, attach a file, or ask for help. Use **Settings → Connections & models** to change connections.

Optional Computer Use asks for the permissions it needs. Import characters and avatars in **Settings → Appearance**. [Features and limits](docs/product.md) · [Content pack guide](docs/content-packs.md)

## Development

On macOS, install Node from [.node-version](.node-version) and Go from [go.mod](go.mod), then run:

```sh
make setup
make check
make run
```

[Development](docs/development.md) · [Windows builds](docs/development.md#native-windows-development) · [Documentation](docs/README.md) · [Issues](https://github.com/caelis-labs/caelis-bot/issues)

## License

Code (starting with the next release after `v0.38.3`): [MIT + NO CLAUDE License (MITNC-1.0)](LICENSE) (`LicenseRef-MITNC-1.0`), a source-available license (not OSI-approved open source) that excludes Anthropic, PBC and related systems. Releases up to and including `v0.38.3` remain under Apache-2.0. [Caelis character and branding license](ASSET-LICENSE.md) · [Whale Girl attribution and CC BY-NC-SA 4.0](art/whale-girl/LICENSE.md) · [Character studio](art/README.md). The paper plane, stick fallback, bundled Caelis protocol snapshot (`protocol/caelis/LICENSE`), Desktop World, and other dependencies retain their own licenses and bundled notices (including the embedded [Apache License, Version 2.0](ASSET-LICENSE.md#apache-license-version-20)).
