import SwiftUI

/// In the brain picker, before a switch to another agent or provider: what
/// goes along and what is lost. Nothing is switched until the user says so.
struct SwitchWarning: View {
    var from: Brain
    var to: Brain
    var preview: SwitchPreview
    var cancel: () -> Void
    var confirm: () -> Void
    @Environment(AcornStore.self) private var store

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .top, spacing: 8) {
                Image(systemName: "exclamationmark.triangle.fill").font(.system(size: 13, weight: .semibold)).foregroundStyle(AcornColor.amber)
                    .padding(.top, 1).accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 3) {
                    Text("\(store.sourceName(for: to)) starts without the whole session").font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.ink)
                    Text(Self.keeps(preview, from: store.sourceName(for: from))).foregroundStyle(AcornColor.inkSecondary)
                    Text(Self.loses(preview)).foregroundStyle(AcornColor.inkSecondary)
                }
                .font(.acornCaption)
                .fixedSize(horizontal: false, vertical: true)
            }
            HStack(spacing: 8) {
                Spacer(minLength: 0)
                Button("Cancel", action: cancel).buttonStyle(.acornSecondary(small: true))
                    .accessibilityIdentifier("switch.cancel")
                Button("Switch to \(store.sourceName(for: to))", action: confirm).buttonStyle(.acornPrimary(small: true))
                    .accessibilityIdentifier("switch.confirm")
            }
        }
        .padding(.horizontal, 14).padding(.vertical, 12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(AcornColor.amber.opacity(0.08))
        .accessibilityElement(children: .contain)
    }

    static func keeps(_ p: SwitchPreview, from: String) -> String {
        let last = p.carried >= p.messages ? String(localized: "all \(p.messages) messages") : String(localized: "the last \(p.carried) of \(p.messages) messages")
        let what = p.messages == 1 ? String(localized: "the message") : last
        return (p.liveSummary ? String(localized: "It gets \(what) and a summary that \(from) writes.") : String(localized: "It gets \(what) and a summary.")) + " " + String(localized: "Memory, files and routines stay.")
    }

    static func loses(_ p: SwitchPreview) -> String {
        guard let size = p.contextTokens?.compact else { return String(localized: "Lost: what the bot read and what its tools returned.") }
        return String(localized: "Lost: what the bot read and what its tools returned (the session holds \(size) tokens).")
    }
}
