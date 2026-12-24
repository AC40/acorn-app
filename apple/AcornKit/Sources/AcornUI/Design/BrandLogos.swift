import SwiftUI
#if canImport(UIKit)
import UIKit
#else
import AppKit
#endif

/// The real logo of an agent, a model provider or a connected service.
///
/// The files are in `Resources/Logos`, made by `Tools/make-logos.mjs` from
/// the ACP agent registry, lobehub/lobe-icons (MIT) and simple-icons (CC0).
/// Logos are trademarks of their owners; Acorn shows them only to name the
/// service.
struct BrandLogo: Hashable {
    /// File name without ".png" and without the ".t" mark.
    var name: String
    /// One colour: drawn in the text colour so it reads in light and dark.
    var isTemplate: Bool

    var image: Image? { BrandLogos.image(self) }
}

enum BrandLogos {
    /// Every logo in the bundle, by name.
    private static let all: [String: BrandLogo] = {
        var out: [String: BrandLogo] = [:]
        for url in Bundle.module.urls(forResourcesWithExtension: "png", subdirectory: "Logos") ?? [] {
            var name = url.deletingPathExtension().lastPathComponent
            let template = name.hasSuffix(".t")
            if template { name.removeLast(2) }
            // A colour version wins over a one-colour version of the same name.
            if out[name] == nil || !template { out[name] = BrandLogo(name: name, isTemplate: template) }
        }
        return out
    }()

    private static var cache: [BrandLogo: Image] = [:]

    static func named(_ name: String) -> BrandLogo? { all[name] }

    static func image(_ logo: BrandLogo) -> Image? {
        if let hit = cache[logo] { return hit }
        guard let url = Bundle.module.url(forResource: logo.name + (logo.isTemplate ? ".t" : ""), withExtension: "png", subdirectory: "Logos") else { return nil }
        #if canImport(UIKit)
        guard let ui = UIImage(contentsOfFile: url.path) else { return nil }
        let image = Image(uiImage: ui)
        #else
        guard let ns = NSImage(contentsOf: url) else { return nil }
        let image = Image(nsImage: ns)
        #endif
        cache[logo] = image
        return image
    }

    // MARK: Brains

    /// Brand logos that are better known than the registry's one-colour mark
    /// of the same agent, by registry id.
    private static let agentBrands: [String: String] = [
        "claude-acp": "claude", "codex-acp": "codex", "gemini": "gemini", "cursor": "cursor", "github-copilot-cli": "githubcopilot",
        "opencode": "opencode", "opencode-v2": "opencode", "amp-acp": "amp", "junie": "junie", "kiro": "kiro", "devin": "devin",
        "qoder": "qoder", "antigravity-acp": "antigravity", "kimi": "kimi", "kimi-code": "kimi", "qwen-code": "qwen",
        "minimax-code": "minimax", "mistral-vibe": "mistral", "grok-build": "grok",
    ]

    /// Words in a provider's id, name or address, and the logo they mean.
    /// The first match wins, so the more specific words come first.
    private static let providerWords: [(String, String)] = [
        // The API provider gets Anthropic's own mark, so it does not look like the Claude agent beside it.
        ("openrouter", "openrouter"), ("anthropic", "anthropic"), ("claude", "claude"), ("azure", "azure"), ("bedrock", "bedrock"),
        ("vertex", "vertexai"), ("gemini", "gemini"), ("google", "gemini"), ("generativelanguage", "gemini"), ("groq", "groq"),
        ("grok", "grok"), ("x.ai", "xai"), ("xai", "xai"), ("mistral", "mistral"), ("deepseek", "deepseek"), ("together", "together"),
        ("fireworks", "fireworks"), ("cerebras", "cerebras"), ("perplexity", "perplexity"), ("ollama", "ollama"),
        ("lmstudio", "lmstudio"), ("lm studio", "lmstudio"), ("huggingface", "huggingface"), ("hugging face", "huggingface"),
        ("moonshot", "moonshot"), ("kimi", "kimi"), ("zhipu", "zhipu"), ("bigmodel", "zhipu"), ("minimax", "minimax"),
        ("dashscope", "qwen"), ("qwen", "qwen"), ("llama", "meta"), ("meta", "meta"), ("cloudflare", "cloudflare"),
        ("vercel", "vercel"), ("github", "github"), ("copilot", "githubcopilot"), ("codex", "codex"), ("openai", "openai"), ("gpt", "openai"),
    ]

    static func agent(id: String) -> BrandLogo? {
        let id = id.lowercased()
        if let brand = agentBrands[id], let logo = all[brand] { return logo }
        if let logo = all["acp-" + id] { return logo }
        // An agent that is not in the registry: go by the words in its id.
        return words(in: id, providerWords)
    }

    static func provider(id: String, kind: ProviderKind?, name: String?, baseURL: String?) -> BrandLogo? {
        // The address says most about a custom provider, then its name, then its kind.
        if let host = baseURL.flatMap({ URL(string: $0)?.host() }), let logo = words(in: host.lowercased(), providerWords) { return logo }
        if let logo = words(in: ((name ?? "") + " " + id).lowercased(), providerWords) { return logo }
        switch kind {
        case .anthropic: return all["anthropic"]
        case .openai: return all["openai"]
        case .openrouter: return all["openrouter"]
        case .google: return all["gemini"]
        default: return nil
        }
    }

    // MARK: Connections

    private static let serviceWords: [(String, String)] = [
        ("executor", "site-executor"), ("onkernel", "site-kernel"), ("kernel", "site-kernel"), ("playwright", "site-playwright"),
        // GitHub's own MCP server is at api.githubcopilot.com: it is GitHub, not Copilot.
        ("github", "github"), ("gitlab", "si-gitlab"), ("bitbucket", "si-bitbucket"),
        ("notion", "notion"), ("linear", "si-linear"), ("resend", "si-resend"), ("brave", "brave"), ("sentry", "si-sentry"),
        ("supabase", "si-supabase"), ("posthog", "si-posthog"), ("gmail", "si-gmail"), ("google drive", "si-googledrive"),
        ("googledrive", "si-googledrive"), ("gdrive", "si-googledrive"), ("google calendar", "si-googlecalendar"),
        ("googlecalendar", "si-googlecalendar"), ("google maps", "si-googlemaps"), ("googlemaps", "si-googlemaps"),
        ("confluence", "si-confluence"), ("jira", "si-jira"), ("atlassian", "si-atlassian"), ("asana", "si-asana"),
        ("trello", "si-trello"), ("discord", "si-discord"), ("telegram", "si-telegram"), ("whatsapp", "si-whatsapp"),
        ("airtable", "si-airtable"), ("zapier", "si-zapier"), ("hubspot", "si-hubspot"), ("shopify", "si-shopify"),
        ("docker", "si-docker"), ("kubernetes", "si-kubernetes"), ("k8s", "si-kubernetes"), ("postgres", "si-postgresql"),
        ("mysql", "si-mysql"), ("sqlite", "si-sqlite"), ("redis", "si-redis"), ("mongodb", "si-mongodb"), ("dropbox", "si-dropbox"),
        ("obsidian", "si-obsidian"), ("todoist", "si-todoist"), ("spotify", "si-spotify"), ("youtube", "si-youtube"),
        ("reddit", "si-reddit"), ("neon", "si-neon"), ("upstash", "si-upstash"), ("intercom", "si-intercom"),
        ("zendesk", "si-zendesk"), ("paypal", "si-paypal"), ("stripe", "si-stripe"), ("raycast", "si-raycast"),
        ("home assistant", "si-homeassistant"), ("homeassistant", "si-homeassistant"), ("home-assistant", "si-homeassistant"),
        ("proton", "si-proton"), ("icloud", "si-icloud"), ("duckduckgo", "si-duckduckgo"), ("wikipedia", "si-wikipedia"),
        ("openstreetmap", "si-openstreetmap"), ("puppeteer", "si-puppeteer"), ("selenium", "si-selenium"), ("figma", "figma"),
        ("cloudflare", "cloudflare"), ("vercel", "vercel"), ("hugging", "huggingface"), ("perplexity", "perplexity"),
        ("openai", "openai"), ("anthropic", "claude"), ("claude", "claude"), ("gemini", "gemini"),
    ]

    /// Plain tools without a brand: a symbol and a colour.
    private static let toolWords: [(String, String, String)] = [
        ("imap", "envelope.fill", "#3B82F6"), ("mail", "envelope.fill", "#3B82F6"), ("filesystem", "folder.fill", "#D99A3B"),
        ("files", "folder.fill", "#D99A3B"), ("fetch", "globe", "#2FA39B"), ("search", "magnifyingglass", "#7C6CD9"),
        ("browser", "macwindow", "#4F7DF3"), ("memory", "brain", "#C0589A"), ("time", "clock.fill", "#6B7280"),
        ("git", "arrow.triangle.branch", "#E0633A"), ("shell", "terminal.fill", "#2B2B2B"), ("terminal", "terminal.fill", "#2B2B2B"),
        ("sql", "cylinder.split.1x2.fill", "#3F6FB5"), ("database", "cylinder.split.1x2.fill", "#3F6FB5"),
        ("calendar", "calendar", "#E0533A"), ("weather", "cloud.sun.fill", "#3B9BD9"),
    ]

    /// The logo for a connection, from its name and its address or command.
    static func service(name: String, detail: String?) -> BrandLogo? {
        // The address or command names the service; the name is the user's own word for it.
        if let detail, let logo = words(in: detail.lowercased(), serviceWords) { return logo }
        return words(in: name.lowercased(), serviceWords)
    }

    static func tool(name: String, detail: String?) -> (symbol: String, tint: Color)? {
        let text = (name + " " + (detail ?? "")).lowercased()
        return toolWords.first { text.contains($0.0) }.map { ($0.1, Color(hex: $0.2)) }
    }

    private static func words(in text: String, _ table: [(String, String)]) -> BrandLogo? {
        for (word, logo) in table where text.contains(word) {
            if let found = all[logo] { return found }
        }
        return nil
    }
}

/// A logo drawn at a size. Up to 20 points it is the bare mark; larger, it
/// sits on a soft tile, like an app icon.
struct LogoMark: View {
    var logo: BrandLogo
    var size: CGFloat
    /// Service logos carry brand colours picked for a light ground (many are
    /// black), so their tile stays light in dark mode.
    var lightTile = false
    @Environment(\.colorScheme) private var scheme

    /// Marks in colour whose main part is black: nothing of them is left on
    /// the dark tile.
    private static let blackMarks: Set<String> = ["kimi", "aws"]
    private var isLight: Bool { lightTile || (scheme == .dark && Self.blackMarks.contains(logo.name)) }

    var body: some View {
        if size <= 20 && !isLight {
            mark.frame(width: size, height: size)
        } else {
            mark
                .padding(size * (logo.name.hasPrefix("site-") ? 0 : 0.19))
                .frame(width: size, height: size)
                .background(isLight ? Color(hex: "#FBFAF7") : AcornColor.surface, in: shape)
                .clipShape(shape)
                .overlay(shape.strokeBorder(AcornColor.hairline))
        }
    }

    private var shape: RoundedRectangle { RoundedRectangle(cornerRadius: size * 0.26, style: .continuous) }

    @ViewBuilder private var mark: some View {
        if let image = logo.image {
            if logo.isTemplate {
                image.renderingMode(.template).resizable().interpolation(.high).scaledToFit()
                    .foregroundStyle(lightTile ? Color(hex: "#1C1B19") : AcornColor.ink)
            } else {
                image.renderingMode(.original).resizable().interpolation(.high).scaledToFit()
            }
        }
    }
}
