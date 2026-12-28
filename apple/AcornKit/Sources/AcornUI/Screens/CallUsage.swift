import SwiftUI
import AcornKit

enum CallUsage {
    static let serverCallsID = "voice-calls"
    static let symbol = "waveform"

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
