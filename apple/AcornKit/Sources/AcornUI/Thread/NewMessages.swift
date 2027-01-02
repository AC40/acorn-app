import SwiftUI

struct NewMessagesLine: View {
    var body: some View {
        LabeledRule(tint: AcornColor.accent.opacity(0.45)) {
            Text("New messages").font(.acornMicro.weight(.semibold)).foregroundStyle(AcornColor.accent).fixedSize()
        }
        .padding(.vertical, 6)
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isHeader)
    }
}

struct SeenEnd: ViewModifier {
    var seq: Int
    var seen: Int?
    var thread: ThreadStore
    @Environment(\.pageVisit) private var visit

    func body(content: Content) -> some View {
        content.overlay(alignment: .bottom) {
            if let seen, seq > seen {
                Color.clear.frame(height: 1)
                    .onScrollVisibilityChange(threshold: 0.5) { if $0, visit?.isOn ?? true { thread.markRead(upTo: min(seq, max(thread.endSeq, seen))) } }
                    .accessibilityHidden(true)
                    .allowsHitTesting(false)
            }
        }
    }
}

struct JumpButton: View {
    var shows: Bool
    var showsBack = false
    var new: Int
    var action: () -> Void
    var onQuestion: (Int) -> Void = { _ in }
    var onBack: () -> Void = {}

    var body: some View {
        HStack(spacing: 8) {
            if showsBack {
                Button(action: onBack) { symbol("arrow.uturn.backward").frame(minWidth: textScaled(34), minHeight: textScaled(34)) }
                    .buttonStyle(.acornFloating(in: Capsule()))
                    .foregroundStyle(AcornColor.ink)
                    .transition(.pop)
                    .help("Back to where you were")
                    .accessibilityLabel("Back to where you were")
            }
            if shows {
                Button(action: action) {
                    HStack(spacing: 6) {
                        symbol("arrow.down")
                        if new > 0 {
                            Text(ThreadMetrics.contentInset > 0 ? String(localized: "\(new > 99 ? "99+" : String(new)) new") : new > 99 ? "99+" : String(new)).font(.acornCallout.weight(.semibold)).monospacedDigit()
                                .contentTransition(.numericText(value: Double(new)))
                        }
                    }
                    .foregroundStyle(new > 0 ? AcornColor.accent : AcornColor.ink)
                    .padding(.horizontal, new > 0 ? 13 : 0)
                    .frame(minWidth: textScaled(34), minHeight: textScaled(34))
                }
                .buttonStyle(.acornFloating(in: Capsule()))
                .contextMenu {
                    Button("Previous Question", systemImage: "arrow.up.message") { onQuestion(-1) }
                    Button("Next Question", systemImage: "arrow.down.message") { onQuestion(1) }
                    Button("Latest Message", systemImage: "arrow.down.to.line", action: action)
                }
                .transition(.pop)
                .help(label)
                .accessibilityLabel(label)
            }
        }
        .padding(.bottom, 12)
        .animation(Motion.quick, value: shows)
        .animation(Motion.quick, value: showsBack)
        .animation(Motion.quick, value: new)
        .frame(maxWidth: .infinity, alignment: .trailing)
        .threadWidth(beyond: ThreadMetrics.contentInset > 0 ? 112 : 0)
        .padding(.horizontal, 16)
    }

    private func symbol(_ name: String) -> some View { Image(systemName: name).font(.system(size: 13, weight: .bold)) }

    private var label: String {
        switch new {
        case 0: String(localized: "Jump to latest")
        case 1: String(localized: "Jump to 1 new message")
        default: String(localized: "Jump to \(new) new messages")
        }
    }
}
