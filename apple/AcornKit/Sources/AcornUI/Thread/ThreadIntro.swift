import SwiftUI

/// Shown at the very top of a thread.
struct ThreadIntro: View {
    var bot: Bot
    /// Nobody has written yet: offer a first message.
    var starters = false

    var body: some View {
        VStack(spacing: 10) {
            BlobView(avatar: bot.avatar, mood: BlobMood(bot.status)).frame(width: 72, height: 72)
            Text(bot.name).font(.acornDisplay(24))
            if !bot.role.isEmpty {
                Text(bot.role).font(.acornBody).foregroundStyle(AcornColor.inkSecondary).multilineTextAlignment(.center)
            }
            Text("@\(bot.handle) · since \(bot.createdAt.formatted(date: .abbreviated, time: .omitted))")
                .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
            if starters { StarterPrompts(bot: bot) }
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 24)
    }
}

/// The top of a group's thread: the members, the group's name, who leads.
struct GroupIntro: View {
    var group: BotGroup
    @Environment(AcornStore.self) private var store

    var body: some View {
        let members = store.members(of: group)
        VStack(spacing: 10) {
            GroupAvatar(group: group, size: 80)
            Text(group.name).font(.acornDisplay(24)).multilineTextAlignment(.center)
            Text(members.map(\.name).allOf)
                .font(.acornBody).foregroundStyle(AcornColor.inkSecondary).multilineTextAlignment(.center)
            Text(intro(lead: members.first))
                .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).multilineTextAlignment(.center)
                .frame(maxWidth: 420)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 24)
    }

    private func intro(lead: Bot?) -> String {
        let since = String(localized: "Since \(group.createdAt.formatted(date: .abbreviated, time: .omitted)).")
        guard let lead else { return since }
        return String(localized: "\(lead.name) answers first and asks others when they can help. Type @ to ask someone directly.") + " " + since
    }
}

struct ThreadSkeleton: View {
    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            HStack { Spacer(minLength: 0); line(0.55, max: 220, height: 36, radius: Radius.panel) }
            bot([0.75, 0.62, 0.5], max: [380, 320, 260])
            HStack { Spacer(minLength: 0); line(0.4, max: 160, height: 36, radius: Radius.panel) }
            bot([0.6, 0.4], max: [300, 200])
        }
        .padding(.vertical, 20)
        .accessibilityLabel("Loading")
    }

    private func bot(_ fractions: [CGFloat], max: [CGFloat]) -> some View {
        HStack(alignment: .top, spacing: 10) {
            SkeletonBlock(width: ThreadMetrics.avatar, height: ThreadMetrics.avatar, radius: ThreadMetrics.avatar / 2)
            VStack(alignment: .leading, spacing: 8) {
                ForEach(fractions.indices, id: \.self) { i in line(fractions[i], max: max[i]) }
            }
        }
    }

    /// A share of the thread's width, at most `max` points. Fixed widths
    /// (up to 380) made the thread wider than an iPhone, and the message
    /// field was cut off at both sides with it.
    private func line(_ fraction: CGFloat, max: CGFloat, height: CGFloat = 11, radius: CGFloat = 5) -> some View {
        SkeletonBlock(width: nil, height: height, radius: radius)
            .containerRelativeFrame(.horizontal, alignment: .leading) { width, _ in min(max, width * fraction) }
    }
}
