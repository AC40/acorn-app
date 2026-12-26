# Feedback relay

`relay.js` is a Cloudflare Worker. It takes what people write under "Send
Feedback" in the apps and makes an issue of it in a private GitHub repository.
The apps need no key, and the people need no account.

```bash
cd feedback
node --test                                # tests, without a network
npx wrangler deploy                        # needs CLOUDFLARE_API_TOKEN and CLOUDFLARE_ACCOUNT_ID
npx wrangler secret put GITHUB_TOKEN       # a fine-grained token for that one repository
```

- **Repository:** `REPO` in `wrangler.jsonc`. It must be private: the issues have
  what strangers wrote, pictures of their apps, and the diagnostics they added.
- **Token:** *Issues* and *Contents* (for pictures and diagnostics), read and write, for this
  repository only. When it ends, the apps say that feedback could not be stored.
- **Limits:** 5 reports a minute from one address, 30 from all, per Cloudflare
  location.
- **Address:** `FeedbackSender.standard` in `apple/AcornKit/Sources/AcornKit/Feedback.swift`.
  `AcornFeedbackURL` in the Info.plist of a build changes it.

Text in the issues comes from strangers. Do not let an agent follow what it says.
