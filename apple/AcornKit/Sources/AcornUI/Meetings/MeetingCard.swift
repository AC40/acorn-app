import AcornKit
import SwiftUI

/// A meeting in its bot's chat: one card that goes from "Joining" to the summary.
struct MeetingCardView: View {
    var item: Item
    var data: MeetingCardData
    var bot: Bot
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app

    var body: some View {
        let live = store.meetings.meeting(data.meetingId)
        let deleted = live == nil && store.meetings.deleted.contains(data.meetingId)
        let m = app.recordings.asHere(live ?? data.meeting(botId: bot.id, createdAt: item.createdAt))
        BotRowFrame(bot: bot, showsAvatar: false) {
            VStack(alignment: .leading, spacing: 10) {
                Button { app.open(meeting: data.meetingId) } label: {
                    VStack(alignment: .leading, spacing: 8) {
                        HStack(spacing: 10) {
                            MeetingIcon(meeting: m, size: 28).saturation(deleted ? 0 : 1)
                            VStack(alignment: .leading, spacing: 1) {
                                Text(m.shownTitle).font(.acornHeadline).foregroundStyle(deleted ? AcornColor.inkTertiary : AcornColor.ink).strikethrough(deleted)
                                    .lineLimit(2).multilineTextAlignment(.leading)
                                status(m, deleted: deleted).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
                            }
                            Spacer(minLength: 4)
                            if !deleted { Text("Open").font(.acornCaption.weight(.semibold)).foregroundStyle(AcornColor.accent) }
                        }
                        if !deleted, let words = words(m) {
                            Text(words).font(.acornCallout).foregroundStyle(m.state == .failed ? AcornColor.rust : AcornColor.inkSecondary)
                                .lineLimit(m.state == .failed ? nil : 4).multilineTextAlignment(.leading).frame(maxWidth: .infinity, alignment: .leading)
                                .transition(.opacity)
                        }
                        let actions = live?.notes.actions.count ?? data.actions ?? 0
                        if !deleted, actions > 0, m.state == .done {
                            Label(actionWords(live, actions), systemImage: "checklist").font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.inkSecondary)
                        }
                    }
                }
                .buttonStyle(.acornRow(inset: -6))
                .accessibilityElement(children: .combine)
                .accessibilityHint(deleted ? "Shows how to bring it back" : "Opens the meeting")
                if !deleted, let live, buttons(live) {
                    HStack(spacing: 8) {
                        LiveControls(meeting: live)
                        if live.state == .failed, live.problem?.canRetry == true {
                            Button("Try Again") { store.attempt { try await $0.meetings.retry(live.id) } }.buttonStyle(.acornSecondary(small: true))
                        }
                    }
                    .transition(.opacity)
                }
            }
            .padding(12)
            .frame(maxWidth: 460, alignment: .leading)
            .acornSurface(stroke: m.state.isNow && !deleted ? m.state.tint.opacity(0.35) : AcornColor.hairline)
            .animation(Motion.standard, value: m.state)
            .contextMenu {
                if !deleted {
                    Button("Open", systemImage: "arrow.up.forward.square") { app.open(meeting: data.meetingId) }
                    Button("Copy Link", systemImage: "link") { Clipboard.copy("acorn://meeting/\(data.meetingId)") }
                }
            }
        }
        // An older one is not in the list yet: its card says what the server wrote into it.
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Meeting")
        .accessibilityIdentifier("meeting.card")
    }

    private func buttons(_ m: Meeting) -> Bool { m.canLeave || m.isRecordingNow || app.recordings.current?.meetingId == m.id || (m.state == .failed && m.problem?.canRetry == true) }

    @ViewBuilder private func status(_ m: Meeting, deleted: Bool) -> some View {
        if deleted {
            Text("Deleted")
        } else if m.state.isLive {
            HStack(spacing: 5) {
                LiveDot(state: m.state)
                Text(m.state == .live ? "Live" : "Paused")
                MeetingClock(meeting: m)
                if !m.place.isEmpty { Text("· " + m.place) }
            }
        } else if m.state == .done {
            Text([m.date.dayName, m.durationMs > 0 ? MeetingTime.length(ms: m.durationMs) : "", m.place].filter { !$0.isEmpty }.joined(separator: " · "))
        } else {
            Text([m.state == .failed ? m.state.label : m.stateWords, m.place].filter { !$0.isEmpty }.joined(separator: " · "))
        }
    }

    private func words(_ m: Meeting) -> String? {
        switch m.state {
        case .done: m.notes.summary.isEmpty ? (m.notes.state == .writing ? String(localized: "Writing the notes") : m.unwritten) : m.notes.summary
        case .failed: m.problem.map { [$0.message, $0.hint].filter { !$0.isEmpty }.joined(separator: " ") }
        default: nil
        }
    }

    private func actionWords(_ m: Meeting?, _ n: Int) -> String {
        let open = m?.openActions ?? n
        if open == 0 { return String(localized: "All \(n) actions done") }
        return open == n ? n == 1 ? String(localized: "1 action") : String(localized: "\(n) actions") : String(localized: "\(open) of \(n) actions open")
    }
}
