import AcornBlob
import AcornKit
import SwiftUI

extension BotState {
    var color: Color {
        switch self {
        case .idle: return AcornColor.moss
        case .thinking, .working: return AcornColor.accent
        case .waitingApproval: return AcornColor.amber
        case .offline: return AcornColor.inkTertiary
        case .error: return AcornColor.rust
        }
    }

    var label: String {
        switch self {
        case .idle: return String(localized: "Idle")
        case .thinking: return String(localized: "Thinking")
        case .working: return String(localized: "Working")
        case .waitingApproval: return String(localized: "Needs approval")
        case .offline: return String(localized: "Offline")
        case .error: return String(localized: "Error")
        }
    }
}

/// A small status dot; pulses while the bot is busy.
struct StatusDot: View {
    var state: BotState
    var size: CGFloat = 8
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        Circle()
            .fill(state.color)
            .frame(width: size, height: size)
            .background {
                if state.isBusy && !reduceMotion {
                    PulseRing(color: state.color, dot: size)
                        .frame(width: size * 2.4, height: size * 2.4)
                        .allowsHitTesting(false)
                }
            }
            .accessibilityLabel(state.label)
            .accessibilityAddTraits(.isImage)
    }
}

/// Three dots that breathe — the bot is writing.
struct TypingDots: View {
    var color = AcornColor.inkTertiary

    var body: some View {
        // Three 6 pt dots with 4 pt between them; 2 pt of room above for the
        // hop.
        TypingDotsLayer(color: color)
            .frame(width: textScaled(26), height: 10)
            .accessibilityLabel("Writing")
    }
}
