# Offboarding MCP — Pre-Flight Setup

## 1. Install System Tools

```bash
# PowerShell Core (required for Exchange Online operations — tools 4, 5)
brew install powershell

# ExchangeOnlineManagement module
pwsh -Command "Install-Module ExchangeOnlineManagement -Scope CurrentUser"

# sshpass (required for Windows PC backups — tool 2)
brew install hudochenkov/sshpass/sshpass

# Go 1.25+ (required to build)
# https://go.dev/dl/
```

## 2. Config Files

All shared configs should already exist at `../configs/`. The only new file you need to create is `config.yaml`.

### config.yaml (new — create this)

Create at `./config.yaml` or `~/.config/offboarding-mcp/config.yaml` (chmod 600):

```yaml
database:
  server: "your-sql-server"
  database: "ERP"
  user: "your-sql-user"
  password: "your-sql-password"
  port: 1433

synology:
  mount_path: "/Volumes/offboarding-archive"

ssh:
  user: "administrator"
  password: "your-windows-admin-password"

ad:
  terminated_ou: "OU=Terminated,OU=Domain Users,DC=example,DC=local"
```

### Shared configs (already exist)

| File | Purpose | Used By Tools |
|------|---------|---------------|
| `../configs/adlogin.json` | LDAP server, bind credentials, base DN | 1, 9, 12 |
| `../configs/msgraph_config.json` | Azure tenant ID, client ID, client secret | 3, 4, 5, 12 |
| `../configs/prontoforms_config.json` | TrueContext API key ID + secret | 10, 12 |
| `../configs/atera_config.json` | Atera API key | 11 |

## 3. Azure App Registration Permissions

The app registration in `msgraph_config.json` needs these **Application** (not Delegated) permissions:

**Microsoft Graph:**

| Permission | Used By |
|-----------|---------|
| `User.ReadWrite.All` | Block sign-in, read user properties |
| `Group.ReadWrite.All` | Remove user from M365/Teams groups |
| `Directory.ReadWrite.All` | Manage user accounts |
| `Files.Read.All` | OneDrive backup |
| `MailboxSettings.ReadWrite` | Set auto-reply |

**Exchange Online:**

The app needs the **Exchange Administrator** role or **Exchange.ManageAsApp** permission for EXO PowerShell commands (mailbox conversion, granting FullAccess, distribution list removal). Access is granted via client credentials with scope `https://outlook.office365.com/.default`.

## 4. Mount Synology

Before running backup tools (2, 3):

```bash
open smb://offboard-svc@synology2/offboarding-archive
```

Verify: `ls /Volumes/offboarding-archive`

## 5. Network Connectivity

| Service | Port | Used By |
|---------|------|---------|
| SQL Server | 1433 | Tools 6, 7, 8, 12 |
| AD/LDAP server | 389 | Tools 1, 9, 12 |
| Windows PCs (SSH) | 22 | Tool 2 |
| `graph.microsoft.com` | 443 | Tools 3, 4, 5, 12 |
| `outlook.office365.com` | 443 | Tools 4, 5 |
| `api.prontoforms.com` | 443 | Tools 10, 12 |
| `app.atera.com` | 443 | Tool 11 |
| Synology NAS (SMB) | 445 | Tools 2, 3 |

## 6. Build & Register

```bash
# Build the MCP server
make build

# Register with Claude Code — add to .mcp.json:
```

```json
{
  "mcpServers": {
    "offboarding": {
      "command": "/path/to/bin/offboarding-mcp",
      "args": []
    }
  }
}
```

Then restart your Claude Code session to pick up the new MCP server.

## 7. Verify

Run `./bin/offboarding-mcp` and check stderr for warnings. All clients are optional except the database — the server will start with warnings for any unavailable service.

| Check | How | Required? |
|-------|-----|-----------|
| SQL connection | No "Error connecting to database" on startup | Yes |
| AD/LDAP | No "AD connection failed" warning | For tools 1, 9, 12 |
| Graph API | No "Graph API not configured" warning | For tools 3, 4, 5, 12 |
| TrueContext | No "TrueContext not configured" warning | For tools 10, 12 |
| Atera | No "Atera not configured" warning | For tool 11 |
| Synology mounted | `ls /Volumes/offboarding-archive` | For tools 2, 3 |
| sshpass installed | `which sshpass` | For tool 2 |
| pwsh installed | `which pwsh` | For tools 4, 5 |
| EXO module | `pwsh -Command "Get-Module ExchangeOnlineManagement -ListAvailable"` | For tools 4, 5 |

## Credential Summary

| Credential | Location | Purpose |
|-----------|----------|---------|
| SQL Server login | `config.yaml` → `database` | ERP user checks and updates |
| AD bind account | `../configs/adlogin.json` | LDAP disable/move/group removal |
| Graph API secret | `../configs/msgraph_config.json` | OneDrive, mailbox, licenses, sign-in |
| TrueContext API key | `../configs/prontoforms_config.json` | ProntoForms user check |
| Atera API key | `../configs/atera_config.json` | Ticket documentation |
| Windows SSH password | `config.yaml` → `ssh.password` | PC file backups |
| Synology account | Entered at mount time | SMB share access |

All config files containing credentials should be chmod 600.
