# Hosting Acorn for Others

You can host Acorn for friends, family, or paying customers using the exact same installer—just provisioned as one dedicated server per person.

## Why One Server per Person

Acorn is designed for a single owner: there are no user accounts, and any paired device has full access to every bot, file, email account, and secret on that server. Giving each user their own VPS ensures strict isolation—a compromised prompt or bug on one server can never reach anyone else's data—and lets any user take a full backup and move to their own hardware at any time.

Never put multiple users on one server, and never share a server that holds your own personal data.

---

## Provisioning with Hetzner (`tools/hosting.sh`)

[`tools/hosting.sh`](../tools/hosting.sh) automates single-tenant servers on Hetzner Cloud using the `hcloud` CLI (authenticated to a dedicated project) and an SSH key:

```bash
export HOSTING_KEY=my-key
tools/hosting.sh new sam        # provisions the VPS and prints a one-time pairing link
tools/hosting.sh list
tools/hosting.sh update --all
tools/hosting.sh backup sam     # copies it to ~/acorn-hosting/backups/sam (HOSTING_BACKUPS)
tools/hosting.sh remove sam
```

`new` creates an Ubuntu VPS with a firewall and Hetzner daily backups, then runs the Acorn installer with:

| Variable | Purpose |
|---|---|
| `ACORN_DOMAIN` | Enables HTTPS immediately |
| `ACORN_AUTO_UPDATE=1` | Applies updates at night, a day after they came out and when no bot works, with automatic backup and rollback |
| `ACORN_HOSTED=1` | Disables features restricted by provider terms (see below) |

Send the generated link to the user—opening it on their Mac or iPhone pairs their device with no password setup. To generate a fresh link later (for a new or lost device), run `tools/hosting.sh link sam`.

For other cloud providers, use [`deploy/cloud-init.yaml`](../deploy/cloud-init.yaml).

---

## Sizing & Cost

- **Acorn server overhead:** ~35 MB RAM.
- **Active ACP agents (Claude, Codex, etc.):** 200–500 MB RAM while running a turn.
- **Recommended per user:** 2 vCPUs and 4 GB RAM comfortably handles one owner with several bots. Add 2–4 GB RAM per concurrent call if enabling [Meetings](CALLS.md).

Factor in VPS, backup, and IPv4 pricing from your provider. Model usage is separate—each user brings their own API keys.

---

## Legal & Provider Rules

- **AGPL-3.0:** Charging for hosted Acorn is explicitly allowed under the [AGPL-3.0](../LICENSE). If you modify Acorn, you must offer your hosted users the corresponding source code under the same license.
- **Claude subscriptions:** Anthropic's terms prohibit third-party services from offering Claude subscription sign-in or proxying subscription requests for other users ([Anthropic Legal & Compliance](https://code.claude.com/docs/en/legal-and-compliance)). Setting `ACORN_HOSTED=1` disables Claude subscription login and requires API keys instead. Check each provider's terms before advertising subscription sign-ins.
- **Data protection:** Hosted servers store private chats, emails, and credentials. In the EU/EEA, prepare a Data Processing Agreement (DPA) with your users, a DPA with your VPS provider, and a privacy policy.
- **Root access transparency:** Because you hold root access to the VPS, state that clearly and disclose who has SSH access.
- **Apple apps:** Users can sign the iPhone app themselves with a free Apple account, but you may not redistribute builds signed under your own personal account. Beyond a small group of friends, join the Apple Developer Program to distribute notarized macOS builds and TestFlight iOS builds (up to 10,000 testers without Xcode).

---

## What's Not Built Yet for a Commercial SaaS

This setup works well for friends and early customers. Running a full self-serve commercial hosting business still requires building:

1. A signup/billing portal that calls `hosting.sh new` on purchase.
2. Customer lifecycle tracking (suspensions, cancellations, data deletion).
3. Uptime monitoring and alerting (`GET /api/info` is public and designed for health checks).
4. Off-provider backup replication and tested disaster recovery.
5. Spend caps if you bundle/resell model API access.
6. A paid Apple Developer account (TestFlight + macOS notarization).
