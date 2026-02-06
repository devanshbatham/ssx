# ssx

A lightweight SSH manager that lets you `ssh` by name and transfer files without typing IPs.

## Setup

1. Install:

```bash
go install github.com/devanshbatham/ssx/cmd/ssx@latest
```

2. Clone & build (optional):

```bash
git clone https://github.com/devanshbatham/ssx.git
cd ssx
go build -o ssx ./cmd/ssx
```

3. Create config (default locations):

- `~/.config/ssx/hosts.json`
- `~/.ssx/hosts.json`

Example:

```json
{
  "default_user": "root",
  "options": {
    "accept_new_host_key": true,
    "strict_host_key_checking": "ask",
    "known_hosts_file": "~/.ssh/known_hosts",
    "default_identity_file": "~/.ssh/id_ed25519"
  },
  "hosts": [
    {
      "name": "web1",
      "address": "10.0.0.10",
      "identity_file": "~/.ssh/id_ed25519",
      "last_login": "2026-02-06T21:33:12Z"
    }
  ]
}
```

## Usage

```bash
ssx list
ssx add web1 10.0.0.10 --user root --identity ~/.ssh/id_ed25519
ssx rm web1
ssx gen -t ed25519 -a 64 -f ~/.ssh/id_ed25519
ssx web1
ssx transfer ./file.txt web1:/root/file.txt
ssx transfer ./dir web1:/root/dir -r
ssx transfer web1:/root/file.txt ./file.txt
ssx transfer web1:/var/log ./logs -r
```

## Notes

- Uses system `ssh` and `scp` under the hood.
- Set `SSX_CONFIG` to point to a custom config path.
- If `accept_new_host_key` is true, `StrictHostKeyChecking=accept-new` is used and overrides `strict_host_key_checking`.
- `SSX_CONFIG` supports `~` expansion.
- `last_login` is updated when a `ssx <host>` session exits successfully and is shown in local time.
- `ssx gen` is a pass-through to `ssh-keygen` (run with no args for interactive prompts).
