# ldap-admin-tool

A CLI tool for administering LDAP users and groups. It automates user account creation, group management, credential PDF generation, and welcome email delivery.

## Prerequisites

- OpenLDAP server with TLS enabled
- Postfix (or compatible MTA) configured on the host for outbound email
- Admin credentials stored on the host (see Configuration)

## Installation

```bash
scp ldap-admin-tool user@your-ldap-server:/tmp/
ssh user@your-ldap-server "sudo mv /tmp/ldap-admin-tool /usr/local/bin/ && sudo chmod +x /usr/local/bin/ldap-admin-tool"
```

## Configuration

```bash
echo -n "YOUR_ADMIN_PASSWORD" | sudo tee /etc/ldap/admin_pass
sudo chmod 600 /etc/ldap/admin_pass
```

Config file locations (in order of precedence): `./config.yaml`, `~/.ldap-admin-tool/config.yaml`, `/etc/ldap-admin-tool/config.yaml`. See `config.yaml.example`.

Environment variables are supported with the prefix `LDAP_ADMIN_TOOL_` (e.g. `LDAP_ADMIN_TOOL_LDAP_SERVER`).

## Usage

### Command Hierarchy

```
ldap-admin-tool
├── user
│   ├── create              Create new LDAP user account
│   │   └── Flags: --first*, --last*, --email*
│   │           --uid, --password, --groups, --gid
│   │           --no-email, --no-pdf
│   ├── query               List all users, or show one with --uid
│   ├── delete              Delete a user (--uid required)
│   └── modify
│       ├── password [PWD]  Change/reset password
│       ├── email <EMAIL>   Update email address
│       ├── add-group       Add to one or more groups
│       └── remove-group    Remove from one or more groups
│
└── groups
    ├── create <NAME>       Create new group
    ├── remove <NAME>       Delete group
    ├── query [NAME]        List all groups, or show one by name
    ├── add-users           Add users to group
    └── remove-users        Remove users from group
```

### User Management

```bash
# Create
ldap-admin-tool user create --first "John" --last "Doe" --email jdoe@example.com --groups printing-a

# Query
ldap-admin-tool user query              # list all
ldap-admin-tool user query --uid jdoe  # show one

# Delete
ldap-admin-tool user delete --uid jdoe

# Modify
ldap-admin-tool user modify password --uid jdoe "NewP@ss1!"
ldap-admin-tool user modify password --uid jdoe        # auto-generate
ldap-admin-tool user modify email --uid jdoe new@example.com
ldap-admin-tool user modify add-group --uid jdoe printing-b admins-cups
ldap-admin-tool user modify remove-group --uid jdoe printing-a
```

### Group Management

```bash
ldap-admin-tool groups create printing-c
ldap-admin-tool groups create printing-c --gid 10050
ldap-admin-tool groups remove printing-c
ldap-admin-tool groups query                   # list all
ldap-admin-tool groups query printing-a        # show one
ldap-admin-tool groups add-users printing-a jdoe jsmith
ldap-admin-tool groups remove-users printing-a jdoe jsmith
```

### Shell Autocompletion

```bash
ldap-admin-tool completion bash | sudo tee /etc/bash_completion.d/ldap-admin-tool
ldap-admin-tool completion zsh > "${fpath[1]}/_ldap-admin-tool"
ldap-admin-tool completion fish | source
```

## Running the API in production

`ldap-admin-tool serve` exposes the same operations as a REST API under `/api/v1`
(authenticated with the `X-Api-Key` header) plus an unauthenticated `/health` endpoint.

Security properties:

- Every request needs the API key (constant-time comparison, min. 32 characters).
- New uids/group names must be lowercase POSIX names; emails and names are validated.
  Existing entries are looked up with a lenient check, and all DNs/filters are escaped.
- Passwords are set through the LDAP Password Modify extended operation, so slapd
  stores them hashed (`olcPasswordHash`) — never as cleartext `userPassword`.
- Error responses never include LDAP internals; full errors go to the service log.
- Swagger UI is disabled unless `enable_swagger: true`.
- The API speaks plain HTTP: bind it to localhost, or to a LAN address with the
  port firewalled to the client host(s) only.

Install on the LDAP server (as root):

```bash
# 1. Binary
install -m 755 ldap-admin-tool /usr/local/bin/ldap-admin-tool

# 2. Service account; members of "ldapadmin" may read the admin password and config
groupadd --system ldapadmin
useradd --system --no-create-home --shell /usr/sbin/nologin --gid ldapadmin ldap-admin-api
chgrp ldapadmin /etc/ldap/admin_pass && chmod 640 /etc/ldap/admin_pass
usermod -aG ldapadmin <your-admin-user>      # to keep using the CLI

# 3. Config (copy config.yaml.example, fill in values, set api_key).
#    The default listen address is 127.0.0.1:8080. If another host calls the API,
#    set listen to this server's LAN address, e.g. listen: "10.0.0.5:8080".
install -d -m 750 -g ldapadmin /etc/ldap-admin-tool
install -m 640 -g ldapadmin config.yaml /etc/ldap-admin-tool/config.yaml

# 4. systemd
install -m 644 deploy/ldap-admin-api.service /etc/systemd/system/
systemctl daemon-reload && systemctl enable --now ldap-admin-api

# 5. Firewall (when listening on a LAN address): only the client may connect
ufw allow from <client-ip> to any port 8080 proto tcp
ufw deny 8080/tcp
ufw status verbose        # rules only apply if this says "Status: active"
```

The unit adds the service to the `postdrop` group so welcome emails can be queued
through Postfix's `sendmail` despite the sandboxing (which implies NoNewPrivileges).

Check it: `curl -s http://<listen>/health` → `{"status":"ok","ldap":"ok",...}`,
logs: `journalctl -u ldap-admin-api -f`.

### What the installation changes on the server

| Change | Before | After |
|---|---|---|
| `/usr/local/bin/ldap-admin-tool` | previous build | new build; previous one kept as `ldap-admin-tool.bak` |
| Group `ldapadmin` | — | created (system group) |
| User `ldap-admin-api` | — | created (system user, no shell, no home); runs the API |
| `<your-admin-user>` | — | added to `ldapadmin` (log out/in to use the CLI) |
| `/etc/ldap/admin_pass` | e.g. `root:root 644` (world-readable) | `root:ldapadmin 640` |
| `/etc/ldap-admin-tool/config.yaml` | — | created, `root:ldapadmin 640`, holds the API key |
| `~<your-admin-user>/.ldap-admin-tool/config.yaml` | per-user config | removed (`/etc` config takes precedence) |
| `/etc/systemd/system/ldap-admin-api.service` | — | installed, enabled at boot, started |
| ufw | — | `allow from <client-ip> to any port 8080`, `deny 8080/tcp` |

Nothing else is touched: slapd, its configuration, the directory data and the
TLS certificates are unchanged.

### Rolling back

Undo the installation in reverse order (as root). Each step is independent, so you
can stop after the first two if you only want the API gone.

```bash
# 1. Stop and remove the API service
systemctl disable --now ldap-admin-api
rm /etc/systemd/system/ldap-admin-api.service
systemctl daemon-reload

# 2. Restore the previous binary
mv /usr/local/bin/ldap-admin-tool.bak /usr/local/bin/ldap-admin-tool

# 3. Remove the firewall rules
ufw delete allow from <client-ip> to any port 8080 proto tcp
ufw delete deny 8080/tcp

# 4. Remove the API config (contains the API key)
rm -r /etc/ldap-admin-tool

# 5. Permissions on the admin password: put back what you had before.
#    Keeping 640 + group ldapadmin is recommended; to revert fully:
#    chgrp root /etc/ldap/admin_pass && chmod 644 /etc/ldap/admin_pass

# 6. Remove the service account and group (after step 5 if you reverted it)
gpasswd -d <your-admin-user> ldapadmin
userdel ldap-admin-api
groupdel ldapadmin
```

Any client using the API (e.g. a web admin panel) stops working after step 1;
remove or rotate its API key as well.

## Architecture

```
ldap-admin-tool/
├── main.go
├── cmd/
│   ├── root.go            # Root command
│   ├── ldap_helper.go     # LDAP connection bootstrap
│   ├── output.go          # Output formatting helpers
│   ├── user.go            # User create command
│   ├── modify.go          # User modify subcommands
│   ├── query.go           # User query/delete commands
│   └── groups.go          # Groups commands
├── internal/
│   ├── config/config.go   # Viper-based configuration
│   ├── ldap/client.go     # LDAP connection and operations
│   ├── mail/sender.go     # Email with PDF attachment
│   ├── password/          # Secure password generation
│   ├── pdf/
│   │   ├── generator.go   # PDF generation
│   │   └── assets/logo.png
│   └── types/user.go      # Shared types
├── go.mod
└── go.sum
```

### Dependencies

| Dependency | Purpose |
|------------|---------|
| [github.com/spf13/cobra](https://github.com/spf13/cobra) | CLI framework |
| [github.com/spf13/viper](https://github.com/spf13/viper) | Configuration management |
| [github.com/go-ldap/ldap/v3](https://github.com/go-ldap/ldap) | LDAP client library |
| [github.com/jung-kurt/gofpdf](https://github.com/jung-kurt/gofpdf) | PDF generation |

## Building from Source

**Requirements:** Go 1.21+

```bash
git clone https://github.com/halladj/ldap-admin-tool.git
cd ldap-admin-tool
go mod tidy
go build -o ldap-admin-tool .
```

Cross-compile for Linux amd64:

```bash
GOOS=linux GOARCH=amd64 go build -o ldap-admin-tool .
```

Defaults for your directory can be baked in at build time, so the CLI works without a config file:

```bash
PKG=github.com/halladj/ldap-admin-tool/internal/config
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w \
  -X $PKG.DefaultLDAPServer=ldaps://ldap01.example.org \
  -X $PKG.DefaultBaseDN=dc=example,dc=org \
  -X $PKG.DefaultPeopleOU=ou=People,dc=example,dc=org \
  -X $PKG.DefaultGroupOU=ou=group,dc=example,dc=org \
  -X $PKG.DefaultAdminDN=cn=admin,dc=example,dc=org \
  -X $PKG.DefaultSenderEmail=noreply@example.org \\
  -X $PKG.DefaultSupportEmail=support@example.org" -o ldap-admin-tool .
```

## Troubleshooting

| Error | Cause | Fix |
|-------|-------|-----|
| `cannot read /etc/ldap/admin_pass` | Missing or wrong permissions | `chmod 600 /etc/ldap/admin_pass` |
| `failed to connect to LDAP` | Server unreachable or TLS issue | Verify LDAP server is accessible |
| `failed to bind as admin` | Wrong admin password | Check `/etc/ldap/admin_pass` |
| `failed to create user` | Duplicate CN/UID or missing OU | Verify user doesn't exist |
| `group 'X' not found` | Group doesn't exist | Use `groups query` to list groups |
| `sendmail failed` | Postfix not running | `sudo systemctl start postfix` |

## License

MIT
