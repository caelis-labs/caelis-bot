<p align="center"><img src="internal/desktop/assets/app-icon.png" width="144" alt="Caelis Bot"></p>

# Caelis Bot

**桌面上的小小伙伴，随时可以帮忙的智能助手。**

[![Checks](https://github.com/caelis-labs/caelis-bot/actions/workflows/ci.yml/badge.svg)](https://github.com/caelis-labs/caelis-bot/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/caelis-labs/caelis-bot)](https://github.com/caelis-labs/caelis-bot/releases)
[![Code license](https://img.shields.io/badge/code-MITNC--1.0-red)](LICENSE)

[English](README.md) · [简体中文](README.zh-CN.md)

Caelis Bot 是一个带有可拖动 3D 角色的个人桌面助手。与本机 Caelis 或 Codex 对话、发送文件、委派后台工作，并维护可编辑的 Markdown 笔记。应用常驻状态栏或托盘，隐藏角色不会停止工作。

## 安装

| 平台 | 下载 | 指南 |
| --- | --- | --- |
| macOS · Apple Silicon | [DMG](https://github.com/caelis-labs/caelis-bot/releases/latest) · 已签名、公证 | [安装说明](docs/release.md#macos) |
| Windows · x64 | [Setup / ZIP](https://github.com/caelis-labs/caelis-bot/releases) · 未签名 | [安装说明](docs/release.md#windows) · ZIP 用户请看下方迁移提示 |
| Linux / WSL · amd64、arm64 | [完整 tar.gz](https://github.com/caelis-labs/caelis-bot/releases/latest) · 签名校验、用户服务 | [安装说明](docs/release.md#linux-headless) |

**Windows ZIP 迁移提示**　完整解压到本人可写、支持私有权限的 NTFS 文件夹，保留
`portable.json`。新版默认将数据保存在程序旁的 `Data`。删除整个解压目录也会删除数据。
旧版资料不会自动导入或删除。请先结束工作、退出 Bot 并私密备份。可以在新目录重新登录，
也可以在当前 PowerShell 窗口设置 `$env:CAELIS_BOT_DATA_DIR = Join-Path $env:LOCALAPPDATA 'Caelis Bot'`
后执行 `.\caelis-bot.exe`，显式沿用原稳定版目录。如要迁移，请在同一账户下将完整备份保留权限复制到空的
`Data`，再核对笔记、运行时路径和登录状态。不要混合两个资料目录或单独复制凭据。
启动异常请按同一启动标识和 PID 检查资料目录里的 `Logs\startup.jsonl`。

使用安装包附带的 `.sha256` 文件核验下载。各平台独立发布，请按指南选择对应安装包和渠道。

## 开始使用

1. 打开 Caelis Bot，选择 **Caelis 或 Codex**。安装包内置 Caelis；Codex 使用本机安装与账户。
2. 连接模型服务或复用已认证的模型，即可开始聊天。
3. 点击角色聊天、添加文件或交代任务，在 **设置 → 连接与模型** 调整连接。

可选的电脑操控会按需申请权限。在 **设置 → 外观** 导入角色和头像。[功能与限制](docs/product.md) · [内容包创作指南](docs/content-packs.md)

## 开发

在 macOS 安装 [.node-version](.node-version) 指定的 Node 和 [go.mod](go.mod) 指定的 Go 后运行：

```sh
make setup
make check
make run
```

[开发指南](docs/development.md) · [Windows 构建](docs/development.md#native-windows-development) · [文档索引](docs/README.md) · [反馈问题](https://github.com/caelis-labs/caelis-bot/issues)

## 许可

代码（自 `v0.38.3` 之后的下一版本起）：[MIT + NO CLAUDE 许可证（MITNC-1.0）](LICENSE)（`LicenseRef-MITNC-1.0`），属于源码可用（source-available）许可证（不属于 OSI 认可的开源许可证），排除了 Anthropic, PBC 及相关系统；`v0.38.3` 及之前的历史版本继续适用 Apache-2.0。[Caelis 角色与品牌授权](ASSET-LICENSE.md) · [鲸鱼娘署名与 CC BY-NC-SA 4.0 授权](art/whale-girl/LICENSE.md) · [角色制作工程](art/README.md)。纸飞机、回退模型、随包 Caelis 协议快照（`protocol/caelis/LICENSE`）、Desktop World 及其他依赖保留各自许可与随包声明（含 [Apache License, Version 2.0](ASSET-LICENSE.md#apache-license-version-20) 全文）。
