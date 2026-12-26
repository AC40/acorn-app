import Foundation

/// Fallback display names for ids like "claude-acp" or "gpt-5.2-codex".
public enum BrainNames {
    /// See `AcornStore.shortModelName`. The description of a "default" entry
    /// starts with the model: "Opus 5.5", "Opus 5.5 with 1M context · Best for…".
    static func short(_ name: String, description: String?) -> String {
        if name.lowercased().hasPrefix("default"), let description {
            var model = description
            for end in [" · ", " with ", " - ", ", ", ". "] { model = model.components(separatedBy: end)[0] }
            if model.count <= 24, model.contains(where: \.isNumber) { return model }
        }
        return name.replacingOccurrences(of: " (recommended)", with: "")
    }

    public static func prettify(_ id: String) -> String {
        let known: [String: String] = [
            "claude-acp": "Claude Agent", "codex-acp": "Codex", "gemini-cli": "Gemini CLI", "opencode": "OpenCode",
            "anthropic": "Anthropic", "openai": "OpenAI", "openrouter": "OpenRouter", "google": "Google", "elevenlabs": "ElevenLabs", "voice-server": String(localized: "Own server"),
        ]
        if let k = known[id] { return k }
        let cleaned = id.replacingOccurrences(of: "-acp", with: "").replacingOccurrences(of: "_", with: " ")
        // The parts of a version are one number: "opus-5-5" is Opus 5.5. A date stays apart.
        let whole = cleaned.replacing(/-(\d{1,2})-(\d{1,2})(?=-|$)/) { "-\($0.1).\($0.2)" }
        return whole.split(separator: "-").map { part in
            let s = String(part)
            if s.allSatisfy({ $0.isNumber || $0 == "." }) { return s }
            if ["gpt", "ai", "cli", "acp"].contains(s.lowercased()) { return s.uppercased() }
            return s.prefix(1).uppercased() + s.dropFirst()
        }.joined(separator: " ")
    }
}
