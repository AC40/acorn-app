# Run Acorn for other people

You can host Acorn for friends or customers. There is no second product for it: each customer gets a small server of their own, and the installer that everybody uses sets it up.

## Why one server for each customer

A bot has a shell, files, passwords and the mail of its owner. Acorn is made for one owner. It has no user accounts, and every connected device may see everything. With one machine for each customer, a mistake in Acorn or a clever bot cannot reach the data of somebody else. A customer can also take a backup and go on at home without you.

Do not put two customers on one server, and do not use a server that holds data of your own.

## How it works

[tools/hosting.sh](../tools/hosting.sh) does it at Hetzner. It needs their program `hcloud`, signed in to a project of its own, and an SSH key.

```bash
export HOSTING_KEY=my-key
tools/hosting.sh new sam        # makes the server, prints the link for the customer
tools/hosting.sh list
tools/hosting.sh update --all
tools/hosting.sh backup sam
tools/hosting.sh remove sam
```

`new` makes a server with Ubuntu, a firewall and daily backups of the provider, and starts the installer with these settings:

| Setting | Why |
|---|---|
| `ACORN_DOMAIN` | https from the first minute |
| `ACORN_AUTO_UPDATE=1` | A new version arrives the next night, with a backup, and goes back by itself when it does not start |
| `ACORN_HOSTED=1` | Turns off what you may not offer to others (see "Rules") |

The customer opens the link on their Mac or iPhone. It connects the device; there is no password. For a lost device or link, run `tools/hosting.sh link sam`.

Other providers work with [cloud-init.yaml](../deploy/cloud-init.yaml).

## Cost and size

The server itself uses about 35 MB of memory. A bot that works with an agent such as Claude or Codex uses 200 to 500 MB while it works. A machine with 2 processors and 4 GB fits one person with some bots. Meetings (the bot that joins calls) need 2 to 4 GB more for each call.

Look at the price list of your provider: the machine, its backups and an IPv4 address cost extra each month. The models are not in it. Each customer brings a key of their own.

## Rules

- **License**: Acorn is under the [AGPL](../LICENSE). You may charge money for hosting it. If you changed it, you must offer your customers the source code of your version.
- **Claude**: Anthropic does not let other companies offer the sign-in to a Claude subscription, or pass requests through one, for their users. So a hosted Acorn refuses it and asks for an API key ([their terms](https://code.claude.com/docs/en/legal-and-compliance)). Read the terms of the other providers before you advertise their sign-in.
- **Privacy**: you store chats, mail and passwords of other people. In the EU you need a contract for data processing with your customers, one with your provider, and a privacy notice.
- **Your access**: with root you can read everything on a customer's server. Say so, and say who has the key.
- **Apps**: a free Apple account lets each customer sign the iPhone app for themselves. You may not hand out copies signed for them. For more than a few friends, join the Apple Developer Program: then TestFlight serves up to 10,000 people without Xcode, and the Mac app opens without a warning.

## What is missing for a real service

This is a base for friends and first customers. For a public service these parts are not there yet:

1. A website where people sign up and pay, which then calls `hosting.sh new`.
2. A record of customers, and what happens when somebody stops paying.
3. Watching the servers, and an alarm. `GET /api/info` answers without a sign-in and is made for it.
4. Backups at a second provider, and a tested way back.
5. Limits for spending with a key of yours, if you want to sell models too.
6. The paid Apple account (TestFlight, notarization).
