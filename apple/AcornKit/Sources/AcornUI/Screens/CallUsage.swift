import SwiftUI
import AcornKit

/// Voice calls on the Usage page. They use seconds and characters, where a
/// model that writes uses tokens.
enum CallUsage {
    /// The id the server gives them in the list of providers.
    static let provider = "voice-calls"
    static let symbol = "waveform"

    /// "12 min heard · 3.4K characters spoken"; nil when there is neither.
    static func words(_ t: UsageTotals) -> String? {
        var parts: [String] = []
        if t.audioSeconds > 0 { parts.append(t.audioSeconds < 60 ? String(localized: "under 1 min heard") : String(localized: "\(Int((t.audioSeconds / 60).rounded()).formatted()) min heard")) }
        if t.characters > 0 { parts.append(t.characters == 1 ? String(localized: "1 character spoken") : String(localized: "\(t.characters.compact) characters spoken")) }
        return parts.isEmpty ? nil : parts.joined(separator: " · ")
    }

    static func note(asOf: String) -> String {
        String(localized: "Voice calls are estimates at the list prices of ElevenLabs from \(asOf). What your ElevenLabs plan includes is not taken off.")
    }
}
