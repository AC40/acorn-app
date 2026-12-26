import SwiftUI

// A long command and an agent's own subagent inside a turn: how long they
// have been at it, what they did, and a button to stop just them. (Acorn's
// background tasks are something else, see Tasks/.)

/// Counts while the work runs, then stays at what it took.
struct WorkClock: View {
    var call: ToolCallData

    var body: some View {
        if let start = call.startedAt {
            if call.isRunning {
                TimelineView(.periodic(from: start, by: 1)) { t in text(max(0, t.date.timeIntervalSince(start))) }
            } else if let end = call.endedAt {
                text(end.timeIntervalSince(start))
            }
        }
    }

    /// Short work needs no clock: only what takes a few seconds shows one.
    @ViewBuilder private func text(_ seconds: TimeInterval) -> some View {
        if seconds >= 3 {
            Text(TaskClock.format(seconds)).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary).monospacedDigit().fixedSize()
        }
    }
}

extension ToolCallData {
    var isRunning: Bool { status == .inProgress || status == .pending }
    var wasStopped: Bool { stopped == true || agent?.state == .stopped }
    /// Failed by itself; what the user stopped did not fail.
    var hasFailed: Bool { status == .failed && !wasStopped }
}

/// Stops one command or subagent; the bot goes on with its turn.
struct StopWorkButton: View {
    var item: Item
    var isAgent: Bool
    @Environment(AcornStore.self) private var store
    @State private var asked = false

    var body: some View {
        Button {
            asked = true
            Task {
                do {
                    try await store.api.stopWork(item: item.id)
                } catch {
                    // It ended by itself in the meantime: that is what was wanted.
                    if AcornError.from(error).code != "not_running" { store.report(error) }
                    asked = false
                }
            }
        } label: {
            Group {
                if asked { ProgressView().controlSize(.mini) } else {
                    Image(systemName: "stop.fill").font(.system(size: 9, weight: .bold))
                }
            }
            .frame(width: textScaled(24), height: textScaled(24))
        }
        .buttonStyle(.acornIcon(size: 24))
        .disabled(asked)
        .help(isAgent ? "Stop this subagent. The bot goes on." : "Stop this command. The bot goes on.")
        .accessibilityLabel(asked ? "Stopping" : isAgent ? "Stop this subagent" : "Stop this command")
    }
}

/// A subagent, opened: what it was asked, its steps and its answer.
struct SubagentDetail: View {
    var agent: Subagent
    @State private var wholePrompt = false

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            if let prompt = agent.prompt, !prompt.isEmpty {
                LabeledSection(String(localized: "Asked")) {
                    VStack(alignment: .leading, spacing: 4) {
                        Text(prompt).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                            .lineLimit(wholePrompt ? nil : 4).fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                        if prompt.count > 320 || prompt.filter({ $0 == "\n" }).count > 3 {
                            Button(wholePrompt ? "Show Less" : "Show All") { Motion.toggle(opening: !wholePrompt) { wholePrompt.toggle() } }
                                .buttonStyle(.acornLink)
                        }
                    }
                }
            }
            if !agent.steps.isEmpty {
                LabeledSection(String(localized: "Steps")) {
                    VStack(alignment: .leading, spacing: 5) {
                        let earlier = agent.stepCount - agent.steps.count
                        if earlier > 0 {
                            Text(earlier == 1 ? "1 earlier step" : "\(earlier) earlier steps").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).padding(.leading, 22)
                        }
                        ForEach(agent.steps) { step in
                            HStack(alignment: .firstTextBaseline, spacing: 8) {
                                Image(systemName: step.kind.symbol).font(.system(size: 9.5, weight: .semibold)).foregroundStyle(step.kind.tint).frame(width: textScaled(14))
                                Text(ToolTitle.display(title: step.title, server: nil, tool: nil).title)
                                    .font(.acornCaption).foregroundStyle(AcornColor.ink).lineLimit(1).truncationMode(.middle)
                                Spacer(minLength: 4)
                                ToolStatusIcon(status: step.status, stopped: agent.state == .stopped)
                            }
                            .accessibilityElement(children: .combine)
                        }
                    }
                }
            }
            if let result = agent.result, !result.isEmpty {
                LabeledSection(String(localized: "Answer")) { MarkdownView(result, size: .callout) }
            } else if agent.steps.isEmpty && (agent.prompt ?? "").isEmpty {
                Text(agent.state == .running ? "No steps yet." : "It took no steps.").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// A part of an opened step: a small title and what it is.
struct LabeledSection<Content: View>: View {
    private let title: String
    private let content: Content

    init(_ title: String, @ViewBuilder content: () -> Content) {
        self.title = title
        self.content = content()
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(title).acornSectionLabel()
            content
        }
    }
}

extension Subagent {
    /// The second line of its row.
    var line: String {
        let count = stepCount == 0 ? nil : stepCount == 1 ? String(localized: "1 step") : String(localized: "\(stepCount) steps")
        let state: String? = switch self.state {
        case .running: steps.last(where: { $0.status == .inProgress || $0.status == .pending })?.title ?? (steps.isEmpty ? String(localized: "Starting") : String(localized: "Working"))
        case .stopped: String(localized: "Stopped")
        case .failed: String(localized: "Did not finish")
        case .detached: String(localized: "Went on after the turn")
        case .done: nil
        }
        return ([String(localized: "Subagent"), state] + [count]).compactMap { $0 }.joined(separator: " · ")
    }
}

/// The sign at the end of a step.
struct ToolStatusIcon: View {
    var status: ToolCallStatus
    var stopped = false

    var body: some View {
        switch status {
        case .pending: Image(systemName: "circle.dotted").foregroundStyle(AcornColor.inkTertiary).font(.system(size: 11)).accessibilityLabel("Waiting")
        case .inProgress: ProgressView().controlSize(.mini).accessibilityLabel("Running")
        case .completed: Image(systemName: "checkmark.circle.fill").foregroundStyle(AcornColor.moss.opacity(0.85)).font(.system(size: 12)).accessibilityLabel("Done")
        case .failed where stopped: Image(systemName: "stop.circle.fill").foregroundStyle(AcornColor.inkTertiary).font(.system(size: 12)).accessibilityLabel("Stopped")
        case .failed: Image(systemName: "xmark.octagon.fill").foregroundStyle(AcornColor.rust).font(.system(size: 12)).accessibilityLabel("Failed")
        }
    }
}
