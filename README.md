# Diarum

<p align="center">
  <img src="site/static/logo.png" alt="Diarum Logo" width="120" />
</p>

<p align="center">
  <em>One entry a day. Open, write, done. &nbsp;|&nbsp; 一天一篇，打开即写，刚刚好。</em>
</p>

[![GitHub Release](https://img.shields.io/github/v/release/songtianlun/diarum)](https://github.com/songtianlun/diarum/releases)
[![GitHub License](https://img.shields.io/github/license/songtianlun/diarum)](https://github.com/songtianlun/diarum/blob/main/LICENSE)


[English](#english) | [中文](#中文)

---

## English

### About

**Diarum** (Chinese: 吾身) - One entry a day. Open, write, done. A simple, elegant, and self-hosted diary application built with Go, SQLite, and modern web technologies. One diary per day — no more, no less — so you can write freely without anxiety.

### Documentation

📖 **Website & docs**: https://docs.diarum.app/en/ — features, deployment guide, releases and blog.

### Online Demo

Try Diarum without installation:

🌐 **Demo Site**: https://demo.diarum.app/

📝 **Demo Account**:
- Username: `demo`
- Password: `demo@1234`

### Screenshots

| Desktop Light | Desktop Dark |
|:---:|:---:|
| ![Desktop Light](site/static/screenshots/desktop-light.png) | ![Desktop Dark](site/static/screenshots/desktop-dark.png) |

| Mobile Light | Mobile Dark |
|:---:|:---:|
| ![Mobile Light](site/static/screenshots/mobile-light.png) | ![Mobile Dark](site/static/screenshots/mobile-dark.png) |

### Features

- 📝 **Markdown Support** - Write your daily thoughts with full Markdown formatting
- 🖼️ **Media Upload** - Attach images and files to your diary entries, with Chevereto image hosting support for flexible switching between built-in media manager and external image hosting
- 🎞️ **Live Photos** - Keeps the motion of iPhone Live Photos (photo + .MOV) and HarmonyOS / Android motion photos (Huawei, Honor, Xiaomi, OPPO, vivo, Samsung, Pixel); HEIC is converted to JPEG. Each photo can loop, play once or stay still, with a default in Settings
- 📱 **Progressive Web App** - Install on any device with offline support and app-like experience
- 🍎 **iPhone App** - Native, local-first client with automatic sync and a configurable media cache; see [diarum-apple](https://github.com/songtianlun/diarum-apple)
- 📤 **One-Click Share** - Share your diary entries instantly with a single tap
- 🔄 **Offline & Auto Sync** - Work offline seamlessly with automatic cache synchronization and real-time sync status monitoring
- 🔗 **Memos Webhook Sync** - Receive Memos create, update, and delete webhook events and sync them into the diary entry for the memo creation date
- 🔒 **Self-Hosted** - Complete control over your personal data
- 🚀 **Easy Deployment** - Single binary with embedded frontend, deploy anywhere
- 📍 **Check-ins & Map** - Check in where you are, or at any spot you pick on the map, and find it with that day's diary. A quick note can take the place along with one tap: what you write, the time, address and coordinates go into the entry together, shown as a picture of the map around it that opens the place on the map. While writing, `/` → Check in puts one right where the cursor is. Photos that know where they were taken are check-ins too (can be turned off in Settings → Image Upload, as can the background scan that reads older photos): everything is on one map, with a time filter. Locations are read from the photos' EXIF data on your own server; the map tiles come from OpenStreetMap or Amap, requested by your browser, and the addresses of check-ins from OpenStreetMap's Nominatim, asked by your server (see `DIARUM_GEOCODER_URL`)
- 💾 **Native SQLite Backend** - Built-in user system, local media storage, and automatic legacy data migration
- 🔧 **Configurable** - Flexible data directory configuration via environment variables or CLI flags
- 🛡️ **Admin Console & Audit Log** - System statistics, user management and an audit log of every API call, with S3 archiving
- 👀 **Visitor Statistics** - Every read of a diary entry (web, API, MCP), including refused and signed-out attempts, recorded per entry so owners can audit who read what and when; switched on by an administrator, with retention, flood protection and S3 archiving

### Quick Start

#### Using Docker

```bash
docker run -d \
  --name diarum \
  -p 8090:8090 \
  songtianlun/diarum:latest
```

Access the application at `http://localhost:8090`

#### Using Docker with Persistent Data

To persist your diary data, mount a volume to the data directory:

```bash
docker run -d \
  --name diarum \
  -p 8090:8090 \
  -v /path/to/your/data:/app/data \
  songtianlun/diarum:latest
```

#### Using Docker Compose

Create a `docker-compose.yml` file:

```yaml
version: '3.8'

services:
  diarum:
    image: songtianlun/diarum:latest
    container_name: diarum
    ports:
      - "8090:8090"
    volumes:
      - ./data:/app/data
    environment:
      - DIARUM_DATA_PATH=/app/data
    restart: unless-stopped
```

Run with:

```bash
docker compose up -d
```

### Configuration

#### Data Directory

You can configure the data directory in three ways (in order of priority):

1. **Command Line Flag**:
   ```bash
   ./diarum serve --data-dir=/custom/path
   ```

2. **Environment Variable**:
   ```bash
   export DIARUM_DATA_PATH=/custom/path
   ./diarum serve
   ```

3. **Default**: `./pb_data` (current directory)

#### Docker Environment Variables

- `DIARUM_DATA_PATH`: Set the data directory path (default: `/app/data`)
- `DIARUM_GEOCODER_URL`: Where the addresses of check-ins are looked up: the reverse endpoint of a Nominatim server (default: `https://nominatim.openstreetmap.org/reverse`), or `off` to never send a check-in's coordinates to one

#### Single Sign-On (OpenID Connect)

Diarum can sign users in through an OpenID Connect provider such as Keycloak, Authentik, Authelia or Zitadel. It uses the authorization code flow with PKCE. It is off unless configured:

| Variable | Meaning |
|---|---|
| `DIARUM_OIDC_ISSUER` | The provider's issuer URL, e.g. `https://sso.example.com/realms/home` |
| `DIARUM_OIDC_CLIENT_ID` | The client ID registered with the provider |
| `DIARUM_OIDC_CLIENT_SECRET` | The client secret (omit for a public client) |
| `DIARUM_OIDC_CLIENT_SECRET_FILE` | A file holding the secret instead, e.g. a Docker secret |
| `DIARUM_OIDC_REDIRECT_URL` | This site's public URL followed by `/api/v1/auth/oidc/callback`; register the same URL with the provider |
| `DIARUM_OIDC_SCOPES` | Scopes to request (default: `openid profile email`) |
| `DIARUM_OIDC_NAME` | The label on the sign-in button (default: `SSO`) |
| `DIARUM_OIDC_ALLOWED_GROUPS` | Comma-separated groups; only their members may sign in through the provider (checked on every sign-in). Write `/parent/child` to require an exact group path (see below) |
| `DIARUM_OIDC_GROUPS_CLAIM` | The ID token claim listing the person's groups or roles (default: `groups`); a dotted name such as `resource_access.diarum.roles` reaches into nested objects |
| `DIARUM_REGISTRATION` | `open` or `closed`. Defaults to `open`, or to `closed` once single sign-on is configured |
| `DIARUM_PASSWORD_LOGIN` | `all` (default) or `admin`, which keeps password sign-in for admins only |

How it behaves:

- **Create the admin first, with a password.** The first account is the admin, so the provider never creates it: until it exists, the sign-in page offers registration even when registration is closed, and signing in through the provider is refused. That password keeps working when the provider is down.
- The first time someone signs in through the provider, an account is created for them if they are in one of `DIARUM_OIDC_ALLOWED_GROUPS`, or, with no groups configured, only if registration is `open`. With registration `closed` and no groups, the provider creates no accounts at all.
- Accounts are tied to the provider's issuer and subject, never to a username or email, so nobody can take over an existing account by claiming its email address. These accounts have no password and cannot be signed in to with one.
- Removing someone from the allowed groups stops their next sign-in. A session they already hold stays valid until it expires (up to 30 days); Diarum sessions cannot be revoked one by one.
- **Use a role, not a group name, when you can.** A group *name* can be forged by anyone who can create groups: Keycloak, for one, allows "/" inside a group name, so a top-level group named `family/journal` has exactly the same path as `/family/journal`. A role that belongs to Diarum's own client cannot be made that way. In Keycloak: create the client role `journal` on the `diarum` client, map it onto the group(s) whose members should get in, add a "User Client Role" mapper (client `diarum`, claim name `resource_access.${client_id}.roles`, ID token on), then set `DIARUM_OIDC_GROUPS_CLAIM=resource_access.diarum.roles` and `DIARUM_OIDC_ALLOWED_GROUPS=journal`. A dotted claim name is followed into nested objects when no claim has that exact name (an exact name wins, so keep claim mappers admin-only). The claim must be a list of strings or a single string; an object counts as no groups at all. Anyone who holds the role gets in, however they got it: through a composite role, or because it was added to the realm's default roles (which admits every user in the realm).
- **If you gate on groups anyway**, have the provider send full paths and list the path (`/journal`): a path only matches exactly, and a plain name such as `journal` matches every group of that name anywhere in the tree. Prefer a top-level group, and remember the gate is only as strong as your control over who may create groups at the provider.
- If the provider moves to a new address, run `diarum users move-issuer <old> <new>`. If someone is deleted and re-created at the provider, they get a new subject: `diarum users identities` shows the links and `diarum users link <user> <issuer> <subject>` gives them their diary back.
- The issuer must use HTTPS (plain HTTP is accepted only on localhost). On an HTTPS site the sign-in cookies use the `__Host-` prefix, so a neighbouring subdomain cannot plant them.
- An incomplete, empty or invalid setting, or an unknown `DIARUM_OIDC_*` variable, stops the server at startup rather than silently leaving single sign-on off or a group limit unset.

### Command Line

The same binary manages users, which is handy inside a container. Commands read the data directory from `--data-dir` or `DIARUM_DATA_PATH` (already set in the Docker image), and work while the server is running.

The first account to register becomes an administrator; everyone after it is a regular user. Administrators can open the admin console at `/admin` (system statistics, users and the system audit log).

```bash
# List users and their roles
diarum users list
diarum users list --json

# Set a role: <user> is a username, email or ID; <role> is "user" or "admin"
diarum users set-role alice admin
diarum users set-role alice user

# Inside Docker
docker exec -it diarum /app/diarum users list
docker exec -it diarum /app/diarum users set-role alice admin
```

Role changes take effect immediately and are written to the system audit log.

### Building from Source

#### Prerequisites

- Go 1.22 or higher
- Node.js 20 or higher

#### Build Steps

```bash
# Clone the repository
git clone https://github.com/songtianlun/diarum.git
cd diarum

# Build frontend
cd site
npm install
npm run build
cd ..

# Build backend
go build -o diarum .

# Run
./diarum serve
```

Or use the Makefile:

```bash
make build
./diarum serve
```

### Development

```bash
# Run with auto-reload (requires air)
make dev

# Build Docker image
make docker-build

# Run tests
make test
```

### Data Storage

Diarum stores application data in `diarum.db` under the configured data directory. On startup, if an older `data.db` exists and `diarum.db` does not, Diarum automatically creates the new database and migrates users, diaries, media metadata, settings, and AI conversation data while leaving the old database untouched.

The system audit log is written asynchronously as one JSON-lines file per day under `logs/system-audit/` in the data directory. By default 3 days are kept locally; finished days can be archived to S3 (kept 30 days by default) and pulled back from the admin console for analysis. Pulled days live in `logs/system-audit/pulled/` until the next daily cleanup.

Diary visits (when an administrator turns visitor statistics on) are kept in their own SQLite file, `visits/visits.db`, so they never grow the main database. Repeated reads by the same visitor on the same device within a minute count once, refused and signed-out attempts are rate limited, and a record cap trims the oldest records. Records are kept 3 years by default; finished days can be archived to S3 (kept 10 years by default) and pulled back in one click from the admin console.

Administrators can set up one **system S3 storage** under Admin → S3 storage (bucket, credentials and a global prefix, `diarum` by default). The audit archive, the visitor statistics archive and — if the administrator allows it — users' automatic backups can each pick "System S3" from their storage dropdown instead of entering their own connection ("Custom S3…" still works). Everything lands below the global prefix: `diarum/audit/`, `diarum/visits/` and `diarum/user-backups/<user id>/`. Each save checks the connection first, and the system S3 cannot be removed while an archive still writes to it.

### Unit Tests

[![codecov](https://codecov.io/gh/songtianlun/diarum/graph/badge.svg?token=S6DXR0YJH2)](https://codecov.io/gh/songtianlun/diarum)
![codecov-graph](https://codecov.io/gh/songtianlun/diarum/graphs/icicle.svg?token=S6DXR0YJH2)

---

## 中文

### 关于

**吾身** (Diarum) - 一天一篇，打开即写，刚刚好。中文名取自"吾日三省吾身"，特点是每天有且仅有一篇日记，告别选择焦虑，致力于打造一款零负担、快记录、怡复盘的日记应用，记录独一无二的人生。

零负担，软件使用非常简单，登陆后打开首页即跳转到今日日记。快记录，打开立刻开始记录，自动保存。怡复盘，可以愉快的完成复盘、总结分析。轻松实现现代化 AI 加持的“吾日三省吾身”。

配置 AI Key 之后自动触发日记向量化，后续可以跟 AI LLM 结合日记开展对话 。自然快速地完成：

 - 今日复盘
 - 周报生成
 - 年终总结
 - 等等

基于 Go、SQLite 和现代 Web 技术构建，简洁、优雅、可自托管。

### 文档

📖 **官网与文档**：https://docs.diarum.app/zh/ —— 功能详解、部署文档、版本发布与博客。

### 在线演示

无需安装即可体验 Diarum：

🌐 **演示站点**: https://demo.diarum.app/

📝 **演示账户**:
- 用户名: `demo`
- 密码: `demo@1234`

开发这款软件的初衷源自自己对日记的需求。现在市面上已经有很多优秀的日记和笔记软件。但都多少有点无法满足自己的需求。我期望的一个日记软件，是打开后立刻可以开始记录，不需要纠结文件名、标题、目录结构。最好是网页的，这样在各种设备都可以使用。我自己的设备涉及 MacBook 、HarmonyOS NEXT 、Android 、Arch Linux 、Windows 。只有网页应用能够很好的快速兼容这些平台。最好是可以很方便的自托管的，确保我自己对数据的掌控，且方便搬家。

于是就做了这样一款软件，英文名叫 Diarum ，中文名叫 “吾身”。使用 go+svelte 开发，轻快好用。花费了大量心思打磨移动端和桌面端的日记体验。现在我个人感觉使用体验已经比较丝滑，可以愉快的记录一天的各种事情。

在核心功能的基础上，集成了一个简单的 RAG 系统，配置好 AI KEY 和 MODEL 之后，会自动触发向量数据库的构建。这样一来跟内置的 AI 助手对话时，就可以将向量匹配到的日记放入上下文，方便的进行分析总结等。此外还提供了一个简单的 API 系统，可以方便的将日记数据对接到 n8n 这样的平台，实现自动化的周报、月报生成等灵活的工作流。

### 截图预览

| 桌面端浅色 | 桌面端深色 |
|:---:|:---:|
| ![桌面端浅色](site/static/screenshots/desktop-light.png) | ![桌面端深色](site/static/screenshots/desktop-dark.png) |

| 移动端浅色 | 移动端深色 |
|:---:|:---:|
| ![移动端浅色](site/static/screenshots/mobile-light.png) | ![移动端深色](site/static/screenshots/mobile-dark.png) |

### 主要功能

- 📝 **Markdown 支持** - 使用完整的 Markdown 格式记录每日想法
- 🖼️ **媒体上传** - 为日记条目添加图片和文件，支持 Chevereto 图床，灵活切换内置媒体管理器或外部图床
- 🎞️ **实况照片** - 保留 iPhone 实况照片（照片 + .MOV）以及 HarmonyOS / 安卓动态照片（华为、荣耀、小米、OPPO、vivo、三星、Pixel）的动态部分，HEIC 自动转为 JPEG；每张可单独设置循环播放、播放一次或不播放，默认方式可在设置中修改
- 📱 **渐进式 Web 应用** - 支持安装到任意设备，离线可用，原生应用般的体验
- 🍎 **iPhone 客户端** - 原生 SwiftUI，本地优先、自动同步，媒体缓存上限可配置，见 [diarum-apple](https://github.com/songtianlun/diarum-apple)
- 📤 **一键分享** - 轻点即可分享日记内容
- 🔄 **离线与自动同步** - 完整离线支持，自动缓存同步，实时查看数据同步状态
- 🔗 **Memos Webhook 同步** - 接收 Memos 新增、更新、删除 webhook 事件，并同步写入 memo 创建日期对应的日记
- 🔒 **自托管** - 完全掌控你的个人数据
- 🚀 **易于部署** - 单一二进制文件，内嵌前端，随处部署
- 💾 **原生 SQLite 后端** - 内置用户体系、本地媒体存储与旧数据自动迁移
- 🔧 **可配置** - 通过环境变量或命令行参数灵活配置数据目录
- 🛡️ **系统后台与审计日志** - 系统统计、用户管理，以及记录每次 API 调用的审计日志，支持归档到 S3
- 👀 **访客统计** - 记录每篇日记的每一次读取（网页、API、MCP），包括被拒绝和未登录的尝试，用户可审计谁在什么时候看过哪篇日记；由管理员开启，支持保留期限、防刷保护和 S3 归档

### 快速开始

#### 使用 Docker

```bash
docker run -d \
  --name diarum \
  -p 8090:8090 \
  songtianlun/diarum:latest
```

在浏览器访问 `http://localhost:8090`

#### 使用 Docker 持久化数据

要持久化你的日记数据，需要挂载数据卷到数据目录：

```bash
docker run -d \
  --name diarum \
  -p 8090:8090 \
  -v /path/to/your/data:/app/data \
  songtianlun/diarum:latest
```

#### 使用 Docker Compose

创建 `docker-compose.yml` 文件：

```yaml
version: '3.8'

services:
  diarum:
    image: songtianlun/diarum:latest
    container_name: diarum
    ports:
      - "8090:8090"
    volumes:
      - ./data:/app/data
    environment:
      - DIARUM_DATA_PATH=/app/data
    restart: unless-stopped
```

运行：

```bash
docker compose up -d
```

### 配置说明

#### 数据目录

你可以通过三种方式配置数据目录（优先级从高到低）：

1. **命令行参数**：
   ```bash
   ./diarum serve --data-dir=/custom/path
   ```

2. **环境变量**：
   ```bash
   export DIARUM_DATA_PATH=/custom/path
   ./diarum serve
   ```

3. **默认值**：`./pb_data`（当前目录）

#### Docker 环境变量

- `DIARUM_DATA_PATH`：设置数据目录路径（默认：`/app/data`）
- `DIARUM_GEOCODER_URL`：查询打卡地址所用的 Nominatim 服务的 reverse 接口（默认：`https://nominatim.openstreetmap.org/reverse`）；设为 `off` 则不会向其发送打卡坐标

#### 单点登录（OpenID Connect）

Diarum 可以通过 Keycloak、Authentik、Authelia、Zitadel 等 OpenID Connect 身份提供方登录，使用带 PKCE 的授权码流程。未配置时该功能关闭：

| 变量 | 含义 |
|---|---|
| `DIARUM_OIDC_ISSUER` | 身份提供方的 issuer 地址，例如 `https://sso.example.com/realms/home` |
| `DIARUM_OIDC_CLIENT_ID` | 在身份提供方注册的客户端 ID |
| `DIARUM_OIDC_CLIENT_SECRET` | 客户端密钥（公开客户端可省略） |
| `DIARUM_OIDC_CLIENT_SECRET_FILE` | 改用文件提供密钥，例如 Docker secret |
| `DIARUM_OIDC_REDIRECT_URL` | 本站的公开地址加上 `/api/v1/auth/oidc/callback`；需在身份提供方注册同一地址 |
| `DIARUM_OIDC_SCOPES` | 请求的 scope（默认：`openid profile email`） |
| `DIARUM_OIDC_NAME` | 登录按钮上的名称（默认：`SSO`） |
| `DIARUM_OIDC_ALLOWED_GROUPS` | 逗号分隔的组名；只有这些组的成员可以通过身份提供方登录（每次登录都会检查）。写成 `/父组/子组` 则要求完全匹配组路径（见下文） |
| `DIARUM_OIDC_GROUPS_CLAIM` | ID token 中列出用户所属组或角色的声明（默认：`groups`）；`resource_access.diarum.roles` 这样带点的名称会沿嵌套对象查找 |
| `DIARUM_REGISTRATION` | `open` 或 `closed`。默认 `open`；配置单点登录后默认 `closed` |
| `DIARUM_PASSWORD_LOGIN` | `all`（默认）或 `admin`，后者只允许管理员使用密码登录 |

行为说明：

- **请先用密码创建管理员。** 第一个账户就是管理员，因此身份提供方从不创建它：在它存在之前，即使注册已关闭，登录页也会提供注册入口，而通过身份提供方登录会被拒绝。这个密码在身份提供方不可用时依然可以登录。
- 用户首次通过身份提供方登录时，如果属于 `DIARUM_OIDC_ALLOWED_GROUPS` 中的某个组，就会为其创建账户；未配置组时，仅在注册为 `open` 时创建。注册为 `closed` 且未配置组时，身份提供方不会创建任何账户。
- 账户与提供方的 issuer 和 subject 绑定，而不是用户名或邮箱，因此无法通过声称某个邮箱来接管已有账户。这类账户没有密码，也无法用密码登录。
- 将某人移出允许的组后，其下一次登录会被拒绝；已持有的会话在过期前（最长 30 天）仍然有效，Diarum 的会话无法逐个撤销。
- **能用角色就不要用组名。** 能创建组的人可以伪造组*名*：例如 Keycloak 允许组名中包含“/”，名为 `family/journal` 的顶层组与 `/family/journal` 路径完全相同。属于 Diarum 自身客户端的角色无法这样伪造。在 Keycloak 中：在 `diarum` 客户端上创建客户端角色 `journal`，把它映射到应当允许登录的组上，添加一个“User Client Role”映射器（客户端 `diarum`，声明名 `resource_access.${client_id}.roles`，开启 ID token），然后设置 `DIARUM_OIDC_GROUPS_CLAIM=resource_access.diarum.roles` 和 `DIARUM_OIDC_ALLOWED_GROUPS=journal`。当没有完全同名的声明时，带点的声明名会沿嵌套对象查找（完全同名的声明优先，因此声明映射器应只允许管理员配置）。该声明必须是字符串列表或单个字符串；值为对象时视为不属于任何组。无论通过何种方式获得该角色都会被允许登录：包括组合角色，或把它加入领域的默认角色（这会允许领域中的所有用户）。
- **如果仍按组限制**，请让身份提供方发送完整路径并写成路径（`/journal`）：路径只做完全匹配，而 `journal` 这样的组名会匹配树中任何位置的同名组。建议使用顶层组，并记住组限制的强度取决于你对身份提供方中“谁能创建组”的控制。
- 身份提供方更换地址时，运行 `diarum users move-issuer <旧地址> <新地址>`。若用户在身份提供方被删除后重建，会得到新的 subject：`diarum users identities` 列出关联，`diarum users link <用户> <issuer> <subject>` 可以把日记交还给他。
- issuer 必须使用 HTTPS（仅 localhost 允许 HTTP）。在 HTTPS 站点上，登录 cookie 使用 `__Host-` 前缀，相邻子域名无法植入。
- 配置不完整、为空、无效，或出现未知的 `DIARUM_OIDC_*` 变量时，服务会在启动时报错退出，而不是悄悄关闭单点登录或取消组限制。

### 命令行

同一个二进制文件可以管理用户，方便在容器中操作。命令通过 `--data-dir` 或 `DIARUM_DATA_PATH`（Docker 镜像已设置）找到数据目录，服务运行时也可以使用。

第一个注册的账户自动成为管理员，之后注册的都是普通用户。管理员可以访问 `/admin` 系统后台（系统统计、用户清单和系统审计日志）。

```bash
# 查看用户清单和身份
diarum users list
diarum users list --json

# 设定身份：<user> 可以是用户名、邮箱或 ID；<role> 为 user 或 admin
diarum users set-role alice admin
diarum users set-role alice user

# 在 Docker 中
docker exec -it diarum /app/diarum users list
docker exec -it diarum /app/diarum users set-role alice admin
```

身份修改立即生效，并会记录到系统审计日志。

### 从源码构建

#### 前置要求

- Go 1.22 或更高版本
- Node.js 20 或更高版本

#### 构建步骤

```bash
# 克隆仓库
git clone https://github.com/songtianlun/diarum.git
cd diarum

# 全量构建
make build

# 运行
./diarum serve
```

### 开发

```bash
# 启动前端开发服务器
make dev-frontend

# 启动后端开发服务器
make dev-backend
```

### 数据存储

Diarum 会在配置的数据目录下使用 `diarum.db` 保存应用数据。启动时如果检测到旧版 `data.db` 且尚不存在 `diarum.db`，会自动创建新数据库并迁移用户、日记、媒体元数据、设置和 AI 对话数据，同时保留旧数据库不变。

系统审计日志异步写入数据目录下的 `logs/system-audit/`，每天一个 JSON Lines 文件。默认本地保留 3 天；已结束的日期可以归档到 S3（默认保留 30 天），并可在系统后台一键拉取回来分析。拉取的日志存放在 `logs/system-audit/pulled/`，下一次每日清理时删除。

开启访客统计后，日记访问记录保存在独立的 SQLite 文件 `visits/visits.db` 中，不会撑大主数据库。同一访客同一设备 1 分钟内重复查看只计一次，被拒绝和未登录的尝试有频率限制，超过记录上限会删除最旧的记录。访客日志默认保留 3 年；已结束的日期可归档到 S3（默认保留 10 年），并可在系统后台一键拉取回来查看。

管理员可以在「系统后台 → S3 存储」中配置一个统一的**系统 S3**（存储桶、密钥和全局前缀，默认 `diarum`）。审计日志归档、访客统计归档，以及（管理员允许时）用户的自动备份，都可以在存储位置下拉框中直接选择「系统 S3」，也可以选择「自定义 S3…」自行填写。所有内容都写在全局前缀下：`diarum/audit/`、`diarum/visits/`、`diarum/user-backups/<用户 ID>/`。每次保存前都会先验证连接；仍有归档在使用时，系统 S3 无法被移除。

### 单元测试

[![codecov](https://codecov.io/gh/songtianlun/diarum/graph/badge.svg?token=S6DXR0YJH2)](https://codecov.io/gh/songtianlun/diarum)
![codecov-graph](https://codecov.io/gh/songtianlun/diarum/graphs/icicle.svg?token=S6DXR0YJH2)

## 加入交流群

如果你在使用 Diarum 过程中有任何问题，欢迎扫描下方二维码，或微信搜索 `frytea26` 添加开发者好友，备注 `diarum`，我会拉你进交流群，大家一起讨论、互相解答。

<img src="docs/assets/wechat-tls2.JPG" alt="Diarum 微信二维码" width="260" />

## Contributing

Contributions are welcome! Please feel free to submit a Pull Request.

## Support

If you encounter any issues or have questions, please [open an issue](https://github.com/songtianlun/diarum/issues).

---

**Made with ❤️ by [songtianlun](https://github.com/songtianlun)**

## Star History

[![Star History Chart](https://api.star-history.com/svg?repos=songtianlun/diarum&type=timeline&legend=top-left)](https://www.star-history.com/#songtianlun/diarum&type=timeline&legend=top-left)
