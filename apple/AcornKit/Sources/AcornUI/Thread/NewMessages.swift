import SwiftUI

/// "New messages", between what the reader has seen and what is new.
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

/// Marks the thread read up to a row once the row's end has been on screen.
/// Only while the reader is above the end (`seen` is nil otherwise).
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

/// To the end of the thread, or to the next message not seen yet.
struct JumpButton: View {
    var shows: Bool
    var new: Int
    var action: () -> Void
    var onQuestion: (Int) -> Void = { _ in }

    var body: some View {
        ZStack {
            if shows {
                Button(action: action) {
                    HStack(spacing: 6) {
                        Image(systemName: "arrow.down").font(.system(size: 13, weight: .bold))
                        if new > 0 {
                            Text(ThreadMetrics.contentInset > 0 ? String(localized: "\(new > 99 ? "99+" : String(new)) new") : new > 99 ? "99+" : String(new)).font(.acornCallout.weight(.semibold)).monospacedDigit()
                                .contentTransition(.numericText(value: Double(new)))
                        }
                    }
                    .foregroundStyle(new > 0 ? AcornColor.accent : AcornColor.ink)
                    .padding(.horizontal, new > 0 ? 13 : 0)
                    .frame(minWidth: textScaled(34), minHeight: textScaled(34))
                    .acornFloating(in: Capsule(), interactive: true)
                    .contentShape(Capsule())
                }
                .buttonStyle(.plain)
                .contextMenu {
                    Button("Previous Question", systemImage: "arrow.up.message") { onQuestion(-1) }
                    Button("Next Question", systemImage: "arrow.down.message") { onQuestion(1) }
                    Button("Latest Message", systemImage: "arrow.down.to.line", action: action)
                }
                .padding(.bottom, 12)
                .transition(.pop)
                .help(label)
                .accessibilityLabel(label)
            }
        }
        // The scroll offset changes without an animation, so the button
        // would pop in and out without this.
        .animation(Motion.quick, value: shows)
        .animation(Motion.quick, value: new)
        // Without a margin (iPhone) it covers what is under it, so it is only
        // as wide as the number.
        // In the right margin when the window has room, so it does not cover
        // the end of a line of text.
        .frame(maxWidth: .infinity, alignment: .trailing)
        .threadWidth(beyond: ThreadMetrics.contentInset > 0 ? 112 : 0)
        .padding(.horizontal, 16)
    }

    private var label: String {
        switch new {
        case 0: String(localized: "Jump to latest")
        case 1: String(localized: "Jump to 1 new message")
        default: String(localized: "Jump to \(new) new messages")
        }
    }
}
