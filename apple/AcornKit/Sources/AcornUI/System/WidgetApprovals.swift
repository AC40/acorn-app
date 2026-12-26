import AcornKit
import SwiftUI
import WidgetKit

// The requests in the "Needs You" widget, with "Allow Once" and "Deny".

/// One tap in a widget: which request, on which server, yes or no.
public nonisolated struct WidgetDecision: Hashable, Sendable {
    public var approvalId: String
    public var account: String
    public var allow: Bool
}

extension EnvironmentValues {
    /// Makes the button of a decision. The widgets set it, where the App
    /// Intents live; without it a request only opens the app.
    @Entry public var widgetDecisionButton: (@MainActor (WidgetDecision, AnyView) -> AnyView)? = nil
}

/// As many requests as fit, each complete. A request whose words do not fit
/// is cut and has no "Allow Once": nobody should allow what they cannot read.
struct WidgetRequests: View {
    var open: [GlanceApproval]
    var glance: Glance
    var isLive: Bool
    var isLarge: Bool
    var now: Date
    @Environment(\.widgetDecisionButton) private var button

    var body: some View {
        ViewThatFits(in: .vertical) {
            ForEach(Array(stride(from: min(open.count, isLarge ? 4 : 1), through: 1, by: -1)), id: \.self) { list($0) }
            list(1, isCut: true)
        }
        .padding(.top, 8)
    }

    private func list(_ count: Int, isCut: Bool = false) -> some View {
        VStack(alignment: .leading, spacing: 12) {
            ForEach(open.prefix(count)) { card($0, isCut: isCut) }
            if isLarge, open.count > count {
                Text("\(open.count - count) more").font(.caption).foregroundStyle(AcornColor.inkTertiary)
            }
        }
    }

    private func card(_ a: GlanceApproval, isCut: Bool) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Link(destination: a.link.url) { words(a, isCut: isCut) }
                .invalidatableContent()
            buttons(a, isCut: isCut)
        }
        .accessibilityElement(children: .contain)
    }

    private func words(_ a: GlanceApproval, isCut: Bool) -> some View {
        HStack(alignment: .top, spacing: 10) {
            WidgetBlob(avatar: a.avatar, size: 28)
            VStack(alignment: .leading, spacing: 1) {
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Text(a.botName).font(.footnote.weight(.semibold)).foregroundStyle(AcornColor.ink).lineLimit(1)
                    Spacer(minLength: 0)
                    Text(AcornWidgetView.age(a.createdAt, now: now)).font(.caption2.weight(.medium).monospacedDigit())
                        .foregroundStyle(AcornColor.inkTertiary).lineLimit(1).layoutPriority(1)
                }
                Text(a.line).font(.caption).foregroundStyle(AcornColor.inkSecondary).lineLimit(isCut ? 2 : nil).privacySensitive()
                if let target = a.target {
                    Text(target).font(.caption2.monospaced()).foregroundStyle(AcornColor.ink).lineLimit(isCut ? 1 : nil).privacySensitive()
                }
                if let note = a.note {
                    Label(note, systemImage: "exclamationmark.triangle.fill").font(.caption2.weight(.medium))
                        .foregroundStyle(a.isSerious ? AcornColor.rust : AcornColor.amber).lineLimit(isCut ? 1 : nil)
                }
            }
        }
        .accessibilityElement(children: .combine)
    }

    private func buttons(_ a: GlanceApproval, isCut: Bool) -> some View {
        // Side by side, or one over the other when large text needs the room.
        ViewThatFits(in: .horizontal) {
            HStack(spacing: 8) { choices(a, isCut: isCut) }
            VStack(spacing: 6) { choices(a, isCut: isCut) }
        }
        .padding(.leading, 38)
    }

    @ViewBuilder private func choices(_ a: GlanceApproval, isCut: Bool) -> some View {
        if let button, a.canAnswer, !isCut, isLive, glance.mayApprove == true {
            button(WidgetDecision(approvalId: a.id, account: glance.accountId, allow: true), AnyView(WidgetButtonLabel(title: "Allow Once", isMain: true)))
                .accessibilityLabel("Allow once: \(AcornWidgetView.sentence(a))")
            button(WidgetDecision(approvalId: a.id, account: glance.accountId, allow: false), AnyView(WidgetButtonLabel(title: "Deny")))
                .accessibilityLabel("Deny: \(AcornWidgetView.sentence(a))")
        } else {
            Link(destination: a.link.url) { WidgetButtonLabel(title: "Open") }
                .accessibilityLabel("Open: \(AcornWidgetView.sentence(a))")
        }
    }
}

struct WidgetButtonLabel: View {
    var title: LocalizedStringKey
    var isMain = false
    @Environment(\.widgetRenderingMode) private var mode

    var body: some View {
        // Tinted, the system keeps only how solid a color is: a full one would hide the words.
        let isTinted = mode != .fullColor
        Text(title).font(.caption.weight(.semibold)).lineLimit(1).minimumScaleFactor(0.8)
            .foregroundStyle(isMain && !isTinted ? AcornColor.onAccent : AcornColor.ink)
            .padding(.horizontal, 10)
            .frame(maxWidth: .infinity, minHeight: 28)
            .acornPill(isTinted ? AcornColor.ink.opacity(isMain ? 0.3 : 0.12) : isMain ? AcornColor.accent : AcornColor.control, stroke: .clear)
            .contentShape(Capsule())
    }
}

/// What became of the last tap, in place of the widget's title.
struct WidgetAnswerLine: View {
    var text: String
    var outcome: WidgetAnswer.Outcome

    var body: some View {
        Label(text, systemImage: symbol).font(.caption.weight(.semibold)).foregroundStyle(tint)
            // One line, as the title it stands for: a second one would push the
            // buttons of the next request out.
            .lineLimit(outcome == .failed ? 2 : 1).minimumScaleFactor(0.8)
    }

    private var symbol: String {
        switch outcome {
        case .allowed: "checkmark.circle.fill"
        case .denied: "xmark.circle.fill"
        case .already: "info.circle.fill"
        case .failed: "exclamationmark.triangle.fill"
        }
    }

    private var tint: Color {
        switch outcome {
        case .allowed: AcornColor.moss
        case .denied, .already: AcornColor.inkSecondary
        case .failed: AcornColor.rust
        }
    }
}
