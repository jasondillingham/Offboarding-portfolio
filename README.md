# Offboarding MCP

**A Model Context Protocol server that orchestrates employee offboarding across Active Directory, Microsoft 365, an ERP system, OneDrive, ProntoForms, and Atera. Hand it a name and a ticket number, get a PASS/FAIL verification report ten minutes later.**

> 🤖 **Active production deployment.** Runs locally on macOS as an MCP server invoked through Claude Code. Built for an internal use case at a 130-person distribution company; this repo is a sanitized public mirror — real names, internal hostnames, IPs, and credentials have been replaced with generic placeholders (`example.local`, `Branch A-F`, `${VAR}` env-var references).

## Why this was worth building

The offboarding process at most companies is a multi-system checklist: disable AD, convert mailbox, remove M365 licenses, clean up the ERP user record, back up the user's PC and OneDrive, deactivate ProntoForms, document the ticket, verify everything stuck. **At a small company without a dedicated IT team, that's an hour per departure across six different consoles** — and the order matters: convert the mailbox before moving the AD account to the Terminated OU, or the Azure AD sync breaks. Check the ERP for open orders before soft-deleting the user, or you orphan sales data with the user's name on it.

The playbook used to live in a markdown file. It was good documentation. It also did absolutely nothing on its own.

This MCP server replaces the playbook. Twelve tools, in workflow order, exposed via stdio MCP transport. Claude Code (or any MCP client) calls them in sequence — or in parallel where safe — and the server enforces the ordering rules at the tool boundary so you can't accidentally do things in the wrong order.

## Highlights

- **One MCP server, twelve tools, six backend integrations** — AD via LDAP, M365 via Microsoft Graph + Exchange Online PowerShell, ERP via MSSQL, ProntoForms (TrueContext) via REST, Atera via REST, plus filesystem operations for PC and OneDrive backups.
- **Workflow ordering enforced by the tool boundary** — `disable_ad_account` removes group membership AND sets the Terminated description AND flips the disabled bit in one call, because there's no scenario where you'd want some-but-not-all of those steps. Forcing the workflow into the tool surface means the LLM doesn't have to remember the order.
- **`verify_offboarding` runs every check across every system** — PASS / FAIL / WARN / SKIP report card. Built as the closer of the workflow; what it actually does is double-duty as a *retrospective* audit on offboardings completed before the server existed.
- **`check_erp_dependencies` is the gatekeeper** — runs seven queries against the ERP for open orders, open quotes, RMAs, POs, default-buyer items, default-salesrep customers, and open transfers. Returns `can_delete: true/false` with a structured reason. Refuses to allow soft-delete if dependencies exist; you have to clear them first.
- **EXO PowerShell auth quirks documented in [`ISSUES.md`](ISSUES.md)** — the `Connect-ExchangeOnline -AccessToken` parameter requires a `SecureString` (not a plain string) in EXO v3.2+, and `-Organization` wants the tenant *domain*, not the GUID. This took an hour to debug the first time. The fix is one wrap with `ConvertTo-SecureString`.
- **Secrets handled via env-var interpolation** — config YAML uses `${VAR}` references; `os.ExpandEnv` resolves them at startup. Designed to plug directly into Bitwarden Secrets Manager via `bws-render-env > .env`. No plaintext credentials in the repo or on disk.

## The twelve tools

In recommended workflow order:

| # | Tool | What it does |
|---|------|-------------|
| 1 | `disable_ad_account` | LDAP: flip ACCOUNTDISABLE, set timestamped description, remove from every group |
| 2 | `backup_user_pc` | SCP user's Desktop / Documents / Downloads from their Windows workstation to a Synology mount |
| 3 | `backup_onedrive` | Recursive download of OneDrive root via Graph API |
| 4 | `convert_mailbox` | EXO PowerShell: convert to shared, grant FullAccess, set auto-reply |
| 5 | `remove_m365_licenses` | Block sign-in, remove from all M365 groups, revoke every license |
| 6 | `check_erp_dependencies` | Seven gating queries — refuses to allow `disable_erp_user` if blockers exist |
| 7 | `clear_taker_password` | NULL out the password field on the ERP user record |
| 8 | `disable_erp_user` | Soft-delete: `delete_flag=Y`, `active=N` (gated by `check_erp_dependencies`) |
| 9 | `move_to_terminated_ou` | LDAP: move the disabled AD account to the Terminated OU |
| 10 | `check_prontoforms` | Search TrueContext for active accounts; flag for manual deactivation |
| 11 | `document_offboarding` | Write a structured note to the Atera ticket, optionally close it |
| 12 | `verify_offboarding` | Cross-system PASS/FAIL/WARN/SKIP report — the audit closer |

## Architecture

```
Claude Code (MCP client)
        │
        │ stdio MCP transport
        ▼
offboarding-mcp (Go binary)
        │
        ├── LDAP ─────── Active Directory
        ├── Graph ──── Microsoft 365 (mailboxes, licenses, groups, OneDrive)
        ├── PowerShell ─ Exchange Online (mailbox conversion, FullAccess grants)
        ├── MSSQL ────── ERP (user lookup, dependency checks, soft-delete)
        ├── REST ─────── TrueContext / ProntoForms (account check)
        ├── REST ─────── Atera (ticket documentation)
        └── SSH/SCP ───── Windows workstations (PC backup via sshpass)
```

## What's interesting in the code

- **[`internal/mcp/server.go`](internal/mcp/server.go)** — MCP tool registration, stdio transport setup
- **[`internal/mcp/ad_tools.go`](internal/mcp/ad_tools.go)** — `disable_ad_account` and `move_to_terminated_ou` — workflow ordering enforced at the tool surface
- **[`internal/mcp/m365_tools.go`](internal/mcp/m365_tools.go)** — `convert_mailbox` (EXO PowerShell with SecureString token wrap) and `remove_m365_licenses` (Graph membership + license iteration)
- **[`internal/mcp/erp_tools.go`](internal/mcp/erp_tools.go)** — `check_erp_dependencies` gating logic + `disable_erp_user` soft-delete
- **[`internal/mcp/verify_tools.go`](internal/mcp/verify_tools.go)** — cross-system audit query
- **[`internal/graph/onedrive.go`](internal/graph/onedrive.go)** — Graph API recursive folder traversal with checkpoint resume
- **[`internal/config/config.go`](internal/config/config.go)** — YAML config + `${VAR}` env-var expansion via `os.ExpandEnv`

## Stack

- **Go** — stdio MCP transport via `modelcontextprotocol/go-sdk`
- **`github.com/go-ldap/ldap/v3`** — Active Directory operations
- **`github.com/microsoft/go-mssqldb`** — ERP queries
- **Microsoft Graph API** — direct HTTP, OAuth2 client credentials flow
- **Exchange Online PowerShell** (v3+) — for the operations Graph doesn't expose (mailbox conversion, FullAccess grants)
- **YAML config** with env-var interpolation
- **systemd / launchd** — service lifecycle (lives on the IT admin's macOS)

## Configuration & secrets handling

The config story is the part of this repo most worth a public look. There's a YAML file (`config.yaml`) that describes the structure, and **secrets live as environment variables** that the YAML references via `${VAR}` placeholders.

```yaml
# config.yaml — secrets are env-var references
database:
  server:   "${DB_SERVER}"
  password: "${DB_PASSWORD}"
graph:
  client_secret: "${GRAPH_CLIENT_SECRET}"
```

At process startup, `os.ExpandEnv` resolves the `${VAR}` references against the environment. So `DB_PASSWORD` lives in your shell, your `.env` file, your secrets manager — **anywhere except this repo and the `config.yaml` on disk.**

Production usage with [Bitwarden Secrets Manager](https://bitwarden.com/products/secrets-manager/):

```bash
# Render env vars from BWS, source them, run the server.
bws-render-env offboarding > .env
set -a; source .env; set +a
./offboarding-mcp
```

Local development:

```bash
cp config.yaml.example config.yaml   # structure (no secrets)
cp .env.example .env                  # then edit .env
set -a; source .env; set +a
./offboarding-mcp
```

`.env` and `config.yaml` are both `.gitignore`d. Never commit either.

## Build

```bash
make build       # → bin/offboarding-mcp
make test
make lint
```

Requires Go 1.21+ and (for tool 4 only) PowerShell Core with the `ExchangeOnlineManagement` module installed via `Install-Module`. See [`PREFLIGHT.md`](PREFLIGHT.md) for the full dependency list.

## Reference

- [`playbook.md`](playbook.md) — Full offboarding checklist with manual fallback steps and an offboarding history table demonstrating the patterns
- [`PREFLIGHT.md`](PREFLIGHT.md) — Dependency installation and shared workspace config setup
- [`ISSUES.md`](ISSUES.md) — Known issues encountered during development, with documented fixes (EXO SecureString quirk, Graph app-registration scopes, etc.)

## Status

Active production deployment. Daily-driver use by the IT admin at a 130-person company. This repo is a sanitized public mirror.

## License

MIT — see [LICENSE](LICENSE).
