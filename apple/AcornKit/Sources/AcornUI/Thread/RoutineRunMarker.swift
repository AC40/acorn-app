import SwiftUI

enum RoutineWords {
    /// "ran at 08:00 · nothing new"
    static func ran(_ item: Item, _ data: RoutineRunData, foundNothing: Bool) -> String {
        if data.beside, item.status == .queued { return String(localized: "waits for its turn") }
        if data.beside, item.status == .cancelled { return String(localized: "was stopped") }
        let at = data.scheduledFor ?? item.createdAt
        // The server was off at the time: say when it really ran.
        let ran = item.createdAt.timeIntervalSince(at) > 180
            ? String(localized: "ran late, at \(item.createdAt.formatted(date: .omitted, time: .shortened))")
            : String(localized: "ran at \(at.formatted(date: .omitted, time: .shortened))")
        return foundNothing ? ran + " · " + String(localized: "nothing new") : ran
    }
}

/// What a run was asked to do. The steps show here when the thread leaves them
/// out: of a run beside the chat, and of one that found nothing.
struct RoutineRunDetails: View {
    var item: Item
    var bot: Bot
    var showsSteps: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            if let prompt = item.text {
                Text(prompt).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).frame(maxWidth: 560, alignment: .leading).selectableText()
            }
            if showsSteps { RunSteps(item: item, bot: bot) }
        }
    }
}

extension AcornStore {
    func besideRun(_ runId: String, botId: String) -> BesideRun? { bot(botId)?.status.beside.first { $0.runId == runId } }
}

/// What runs beside the chat do now; nothing once they are done. It reads the
/// bot's live status in a view of its own, so that only these few words are
/// drawn again when it changes, not the row.
struct BesideRunsState: View {
    var botId: String
    var runIds: [String]
    @Environment(AcornStore.self) private var store

    var body: some View {
        let runs = runIds.compactMap { store.besideRun($0, botId: botId) }
        if let run = runs.first(where: \.waiting) ?? runs.first {
            HStack(spacing: 5) {
                if run.waiting {
                    Image(systemName: "hand.raised.fill").font(.system(size: 9, weight: .semibold)).foregroundStyle(AcornColor.amber).accessibilityHidden(true)
                } else {
                    ProgressView().controlSize(.mini)
                }
                Text(run.waiting ? "needs your OK" : "works beside the chat").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
            }
        }
    }
}

struct BesideRunStop: View {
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

/// The tool calls and thinking of a run, which the thread itself leaves out
/// (`ThreadLayout.besideTurns`, `ThreadLayout.emptyRuns`).
private struct RunSteps: View {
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
