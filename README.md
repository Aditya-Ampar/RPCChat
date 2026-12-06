# RPCChat

A concurrent, multi-room chat service written in Go. Clients talk to the server over **gRPC with TLS**, authenticate with **bearer session tokens**, and exchange messages through a **bidirectional streaming RPC** backed by **SQLite**.

RPCChat started as a minimal `net/rpc` skeleton and was built up in stages, with security as the main theme: transport encryption, authentication, input validation, rate limiting and authorization were each added and tagged as their own release (see [Release history](#release-history)).

## Features

- **gRPC API** defined in Protocol Buffers (`api/proto/chat/v1/chat.proto`)
- **TLS** on all connections (TLS 1.2 minimum, self-signed certificate for development)
- **Accounts**: registration and login with bcrypt-hashed passwords
- **Session tokens**: 256-bit random tokens, only the SHA-256 hash is stored, 1-hour expiry, server-side revocation on logout
- **Rooms**: create rooms, join rooms, per-room membership checks on every read and write
- **Live chat**: one bidirectional stream per client, with history replay on connect and live broadcast through an in-memory hub
- **Message history**: paginated retrieval with `after_message_id` and a limit
- **Persistence**: SQLite (pure-Go driver, no CGO) in WAL mode, with versioned schema migrations
- **Input validation and rate limiting**: username and password rules, 64 KiB message cap, per-user token bucket (20 msg/s, burst 30)

## Architecture

```text
 ┌──────────────┐        gRPC over TLS        ┌───────────────────────────────┐
 │  CLI client  │ ◄─────────────────────────► │         gRPC server           │
 │ cmd/grpc-    │   unary RPCs + Chat stream  │      cmd/grpc-server          │
 │ client       │                             │                               │
 └──────────────┘                             │  Auth interceptors (unary +   │
                                              │  stream): validate bearer     │
                                              │  token, attach user to ctx    │
                                              │             │                 │
                                              │             ▼                 │
                                              │  ChatService (grpcserver)     │
                                              │   ├─ validation               │
                                              │   ├─ membership checks        │
                                              │   ├─ rate limiter             │
                                              │   └─ Hub (room → subscribers) │
                                              │             │                 │
                                              │             ▼                 │
                                              │  SQLite (users, sessions,     │
                                              │  rooms, room_members,         │
                                              │  messages)                    │
                                              └───────────────────────────────┘
```

**Request flow.** Every RPC except `Register` and `Login` passes through an auth interceptor that reads the `authorization: Bearer <token>` metadata, validates the token against the `sessions` table, and puts the authenticated user into the request context. Handlers then check room membership, apply validation and rate limits, write to SQLite, and broadcast to live subscribers.

**Live chat.** `Chat` is a bidirectional stream. The client's first frame must be a `Subscribe` for a room. The server subscribes to the room's hub *before* reading history (so nothing is missed in between), replays history, then forwards live messages, de-duplicating by message ID. Later client frames are `SendChatMessage` and go through the same path as the unary `SendMessage`.

## Project layout

```text
RPCChat/
├── api/proto/chat/v1/chat.proto     # Service and message definitions
├── gen/chat/v1/                     # Generated protobuf + gRPC code
├── cmd/
│   ├── grpc-server/                 # gRPC server (current)
│   ├── grpc-client/                 # Interactive CLI client (current)
│   ├── server/                      # Legacy net/rpc server (pre-gRPC)
│   └── client/                      # Legacy net/rpc client
├── internal/
│   ├── auth/                        # Password hashing, token issue/validate/revoke
│   ├── chat/                        # In-memory room hub and subscribers
│   ├── database/                    # SQLite access, models, migrations
│   ├── grpcserver/                  # ChatService implementation + auth interceptors
│   └── ratelimit/                   # Token-bucket limiter
└── certs/generate-certs.sh          # Dev TLS certificate generator
```

## Getting started

### Prerequisites

- Go (see `go.mod` for the required version)
- `openssl` (to generate the development certificate)

### 1. Generate a TLS certificate

```bash
./certs/generate-certs.sh
```

This creates `certs/server.crt` and `certs/server.key` (valid for `localhost` and `127.0.0.1`, 365 days). Re-run with `--force` to regenerate.

### 2. Start the server

```bash
go run ./cmd/grpc-server
```

The server listens on `:50051` and creates `chat.db` in the working directory on first run. `Ctrl+C` triggers a graceful shutdown.

### 3. Start a client

In another terminal, from the repository root (the client reads `certs/server.crt` by relative path):

```bash
go run ./cmd/grpc-client
```

### Client commands

| Command | Description |
|---|---|
| `register <username> <password>` | Create an account |
| `login <username> <password>` | Log in and store the session token |
| `create-room <name>` | Create a room |
| `join-room <room_id>` | Join an existing room |
| `history <room_id>` | Print recent messages from a room |
| `chat <room_id>` | Open the live chat stream (`/exit` to leave) |
| `help` | List commands |
| `quit` | Exit |

Example session:

```text
rpcchat> register alice correct-horse-battery
rpcchat> login alice correct-horse-battery
rpcchat> create-room general
rpcchat> chat 1
Connected to room 1. Type /exit to leave.
> hello everyone
```

To try it with two users, run a second client in another terminal, register a second account, `join-room 1`, then `chat 1`.

## API overview

Defined in `api/proto/chat/v1/chat.proto`:

| RPC | Auth required | Purpose |
|---|---|---|
| `Register` | No | Create an account |
| `Login` | No | Exchange credentials for a session token |
| `Logout` | Yes | Revoke the current session token |
| `CreateRoom` | Yes | Create a room (creator is recorded) |
| `JoinRoom` | Yes | Become a member of a room |
| `SendMessage` | Yes, member | Post a message to a room |
| `GetHistory` | Yes, member | Fetch messages after a given ID, with a limit |
| `Chat` (bidi stream) | Yes, member | Live subscribe and send |

### Validation limits

| Field | Rule |
|---|---|
| Username | 1–32 characters, letters, digits and underscores only |
| Password | 8–72 bytes (72 is bcrypt's maximum) |
| Room name | 1–64 bytes |
| Message content | 1 byte – 64 KiB |
| History limit | 1–100 (default 50) |
| Message rate | 20/sec per user, burst of 30 |

## Security design

| Area | Implementation |
|---|---|
| Transport | TLS 1.2+ on the gRPC listener; client pins the server certificate |
| Passwords | bcrypt (default cost); never logged or stored in plaintext |
| Sessions | Random 32-byte tokens; only the SHA-256 hash is stored; 1-hour lifetime; revocable |
| Login errors | Identical response for unknown user and wrong password |
| Authorization | Membership checked before sending, reading history, or subscribing |
| Input | Length and character validation on all user-supplied fields |
| Abuse control | Per-user token-bucket rate limit on message sending |
| Database | Parameterised queries, foreign keys enforced, WAL mode |

## Testing

```bash
go test ./...
```

Tests cover authentication and token handling, the room hub, database operations, and the gRPC service layer (`internal/grpcserver/service_test.go`). Run with `-race` to check the concurrent paths:

```bash
go test -race ./...
```

## Regenerating protobuf code

If you change `chat.proto`:

```bash
protoc --go_out=. --go_opt=paths=source_relative \
       --go-grpc_out=. --go-grpc_opt=paths=source_relative \
       api/proto/chat/v1/chat.proto
```

Adjust the output paths to match your layout (generated files currently live under `gen/chat/v1/`).

## Release history

| Tag | Highlights |
|---|---|
| `v0.1.0` | Initial `net/rpc` chat service |
| `v0.1.1` | SQLite scaffold (no security controls yet) |
| `v0.2.0` | TLS transport encryption |
| `v0.2.1` | Token-based authentication |
| `v0.2.2` | Input validation |
| `v0.3.0` | First hardening sprint complete (adds rate limiting) |
| `v0.4.0` | User registration, persistent auth, two-user chat |

The move to gRPC, rooms, persistent sessions, streaming chat and the hub came after `v0.4.0`.

## Known limitations

- **Self-signed certificate.** Fine for development; use a CA-issued certificate or your own CA for any real deployment.
- **Single node.** The hub is in-memory, so live broadcast only works within one server process.
- **Slow subscribers can miss live messages.** If a client's buffer (64 messages) fills, the hub drops messages for that client rather than blocking others. They remain in history and can be fetched with `GetHistory`.
- **No login throttling.** Rate limiting currently covers message sending only.
- **Sessions are never purged.** Expired and revoked rows stay in the `sessions` table.
- **Legacy `net/rpc` binaries** (`cmd/server`, `cmd/client`) are kept for reference and are not the supported entry points.

## Roadmap

- Login and registration rate limiting / lockout
- Expired-session cleanup
- Structured logging and security event monitoring
- Room roles and permissions (owner, moderator)
- CI pipeline with `go vet`, `staticcheck`, `govulncheck` and `go test -race`
- Containerised deployment

## License

No license has been specified yet. Add a `LICENSE` file (MIT or Apache-2.0 are common choices) before sharing the project more widely.
