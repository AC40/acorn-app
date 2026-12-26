import AcornKit
import SwiftUI

/// The buttons of a block, side by side, each with its state.
struct PageButtonsView: View {
    var buttons: [PageBlock.ButtonSpec]
    @Environment(PageDataContext.self) private var context
    @Environment(\.onPaper) private var print

    var body: some View {
        if !print {
            let found = buttons.map { ($0, context.data.action(label: $0.label, kind: $0.kind, target: $0.target)) }
            VStack(alignment: .leading, spacing: 7) {
                FlowLayout(spacing: 8) {
                    ForEach(Array(found.enumerated()), id: \.offset) { _, f in button(f.0, f.1) }
                }
                ForEach(Array(found.enumerated()), id: \.offset) { _, f in
                    if let a = f.1, let s = status(a) {
                        Label(found.count > 1 ? "\(a.label) · \(s.text)" : s.text, systemImage: s.symbol)
                            .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).labelStyle(TintedIcon(tint: s.tint)).fixedSize(horizontal: false, vertical: true)
                            .transition(.reveal)
                    }
                }
            }
            .animation(Motion.standard, value: context.data.actions)
        }
    }

    private static func symbol(_ kind: String) -> String {
        switch kind {
        case "message": "paperplane"
        case "task": "square.stack.3d.up"
        default: "play"
        }
    }

    @ViewBuilder private func button(_ spec: PageBlock.ButtonSpec, _ a: PageAction?) -> some View {
        let running = a?.run?.state == .running || a.map { context.pressing.contains($0.key) } == true
        let b = Button { if let a { context.press(a) } } label: {
            HStack(spacing: 6) {
                ZStack {
                    if running { ProgressView().controlSize(.mini) } else {
                        Image(systemName: Self.symbol(spec.kind)).font(.system(size: 11, weight: .semibold))
                    }
                }
                .frame(width: 14, height: 14)
                Text(spec.label).lineLimit(1)
            }
        }
        .disabled(a == nil || a?.problem != nil || running || context.readOnly)
        .help(a?.problem ?? a?.does ?? "")
        .accessibilityHint(a?.does ?? "")
        .accessibilityValue(running ? "Running" : "")
        if a?.primary == true { b.buttonStyle(.acornPrimary(small: compact)) } else { b.buttonStyle(.acornSecondary(small: compact)) }
    }

    private var compact: Bool {
        #if os(macOS)
        true
        #else
        false
        #endif
    }

    private static func sentence(_ s: String) -> String {
        s.prefix(1).uppercased() + s.dropFirst() + (s.hasSuffix(".") ? "" : ".")
    }

    private func status(_ a: PageAction) -> (text: String, symbol: String, tint: Color)? {
        if let p = a.problem { return (Self.sentence(p), "exclamationmark.triangle", AcornColor.amber) }
        guard let r = a.run else { return nil }
        let detail = r.detail.map { $0.isEmpty ? "" : " " + $0 } ?? ""
        let when = r.finishedAt.map { " · " + PageTime.short($0) } ?? ""
        return switch r.state {
        case .running: (String(localized: "Running…") + detail, "ellipsis", AcornColor.inkSecondary)
        case .done: ((detail.isEmpty ? String(localized: "Done") : String(detail.dropFirst())) + when, "checkmark.circle", AcornColor.moss)
        case .failed: (String(localized: "Failed") + "." + detail + when, "xmark.circle", AcornColor.rust)
        }
    }
}

/// A coloured symbol, with the words in the colour around it.
private struct TintedIcon: LabelStyle {
    var tint: Color
    func makeBody(configuration: Configuration) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 5) {
            configuration.icon.foregroundStyle(tint)
            configuration.title
        }
    }
}
