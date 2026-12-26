import SwiftUI

/// "Morning briefing ran at 08:00" in the thread. A run beside the chat also
/// shows here that it works, with Stop, and its steps once opened: between
/// the chat's own messages they would only confuse.
struct RoutineRunMarker: View {
    var item: Item
    var data: RoutineRunData
    var bot: Bot
    @State private var expanded = false

    var body: some View {
        VStack(spacing: 6) {
            HStack(spacing: 6) {
                Button { Motion.toggle(opening: !expanded) { expanded.toggle() } } label: {
                    HStack(spacing: 6) {
                        Image(systemName: "clock.arrow.circlepath").font(.system(size: 11, weight: .semibold)).foregroundStyle(AcornColor.sky)
                        Text(data.routineName.isEmpty ? String(localized: "Routine") : data.routineName).font(.acornCaption.weight(.semibold)).foregroundStyle(AcornColor.ink)
                            .lineLimit(1)
                        if data.beside {
                            BesideRunState(botId: bot.id, runId: data.runId ?? "", rest: item.status == .queued ? String(localized: "waits for its turn") : item.status == .cancelled ? String(localized: "was stopped") : ranAt)
                        } else {
                            Text(ranAt).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                        }
                        Image(systemName: "chevron.down").font(.system(size: 8, weight: .bold)).foregroundStyle(AcornColor.inkTertiary)
                            .rotationEffect(.degrees(expanded ? 180 : 0))
                    }
                    .padding(.horizontal, 12).padding(.vertical, 6)
                    .acornPill(AcornColor.sky.opacity(0.09), stroke: AcornColor.sky.opacity(0.22))
                }
                .buttonStyle(.plain)
                .accessibilityHint(expanded ? "Hides the task" : "Shows the task")
                if data.beside { BesideRunStop(botId: bot.id, data: data, queued: item.status == .queued) }
            }
            if expanded {
                VStack(spacing: 10) {
                    if let prompt = item.text {
                        Text(prompt).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                            .multilineTextAlignment(.center).frame(maxWidth: 480).selectableText()
                    }
                    if data.beside { BesideRunSteps(item: item, bot: bot) }
                }
                .transition(.reveal)
            }
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 4)
    }

    private var ranAt: String {
        let at = data.scheduledFor ?? item.createdAt
        // The server was off at the time: say when it really ran.
        if item.createdAt.timeIntervalSince(at) > 180 { return String(localized: "ran late, at \(item.createdAt.formatted(date: .omitted, time: .shortened))")}
        return String(localized: "ran at \(at.formatted(date: .omitted, time: .shortened))")
    }
}

extension AcornStore {
    func besideRun(_ runId: String, botId: String) -> BesideRun? { bot(botId)?.status.beside.first { $0.runId == runId } }
}

/// Reads the bot's live status in a view of its own, so that only these few
/// words are drawn again when it changes, not the row.
private struct BesideRunState: View {
    var botId: String
    var runId: String
    /// The words when the run does not work now.
    var rest: String
    @Environment(AcornStore.self) private var store

    var body: some View {
        if let run = store.besideRun(runId, botId: botId) {
            HStack(spacing: 5) {
                if run.waiting {
                    Image(systemName: "hand.raised.fill").font(.system(size: 9, weight: .semibold)).foregroundStyle(AcornColor.amber)
                } else {
                    ProgressView().controlSize(.mini)
                }
                Text(run.waiting ? "needs your OK" : "works beside the chat").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            }
        } else {
            Text(rest).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
        }
    }
}

private struct BesideRunStop: View {
    var botId: String
    var data: RoutineRunData
    /// Four runs work at once; this one still waits.
    var queued: Bool
    @Environment(AcornStore.self) private var store
    @State private var stopping = false

    var body: some View {
        if let runId = data.runId, queued || store.besideRun(runId, botId: botId) != nil {
            Button {
                stopping = true
                Task {
                    do { try await store.stopRun(routineId: data.routineId, runId: runId); Haptics.success() } catch { store.report(error) }
                    stopping = false
                }
            } label: { Image(systemName: "stop.fill") }
                .buttonStyle(.acornIcon(size: 26))
                .disabled(stopping)
                .help("Stop this run")
                .accessibilityLabel("Stop \(data.routineName)")
        }
    }
}

/// The tool calls and thinking of a run beside the chat, which the thread
/// itself leaves out (`ThreadLayout.besideTurns`).
private struct BesideRunSteps: View {
    /// The marker of the run.
    var item: Item
    var bot: Bot
    @Environment(AcornStore.self) private var store

    var body: some View {
        let all = store.thread(for: bot).items
        // More than one turn when the run started background tasks.
        let later = item.besideRunId.flatMap { run in run.isEmpty ? nil : all.filter { $0.kind == .taskResults && $0.besideRunId == run } } ?? []
        let turns = Set(([item] + later).compactMap(\.turnId))
        let items = all.filter { $0.turnId.map(turns.contains) ?? false }
        let steps = items.filter { $0.kind == .toolCall || $0.kind == .thinking }
        VStack(alignment: .leading, spacing: 8) {
            if steps.contains(where: { $0.kind == .toolCall }) {
                WorkGroupView(items: steps, bot: bot)
            } else if !steps.isEmpty {
                ThinkingView(items: steps)
            }
            if let end = items.last(where: { $0.kind == .turnSummary }), case .turnSummary(let d) = end.payload {
                TurnSummaryView(data: d, stopped: end.status == .cancelled)
            }
        }
        .frame(maxWidth: 560, alignment: .leading)
    }
}

/// Over the answer of a run beside the chat: whose answer it is.
struct BesideAnswerLabel: View {
    var name: String

    var body: some View {
        Label(name, systemImage: "clock.arrow.circlepath")
            .font(.acornMicro.weight(.medium))
            .foregroundStyle(AcornColor.inkTertiary)
            .lineLimit(1)
            .accessibilityLabel("From the routine \(name)")
    }
}
