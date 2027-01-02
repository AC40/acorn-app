#if os(iOS)
import AcornKit
import AcornUI
import ActivityKit
import SwiftUI
import WidgetKit

struct WorkActivityWidget: Widget {
    var body: some WidgetConfiguration {
        ActivityConfiguration(for: WorkActivityAttributes.self) { context in
            let _ = AcornTheme.useShared()
            // The system picks the side of the text and of the background on
            // its own, and not the same one: cream on white was not readable.
            let side = AppearanceMode.shared ?? .dark
            let s = Self.complete(context)
            WorkActivityView(state: s, isStale: context.isStale)
                .environment(\.colorScheme, side)
                .activityBackgroundTint(AcornColor.canvas.fixed(side))
                .activitySystemActionForegroundColor(AcornColor.ink.fixed(side))
                .widgetURL((s.bots.count > 1 ? .inbox : s.link).url)
        } dynamicIsland: { context in
            let _ = AcornTheme.useShared()
            let s = Self.complete(context), stale = context.isStale, one = s.bots.count < 2
            return DynamicIsland {
                DynamicIslandExpandedRegion(.leading) { if one { WorkFace(bot: s.bots.first, size: 40).padding(.leading, 4) } }
                DynamicIslandExpandedRegion(.trailing) { if one { WorkTrailing(state: s, isStale: stale).environment(\.colorScheme, .dark).padding(.trailing, 4) } }
                DynamicIslandExpandedRegion(.center) { if one { Text(WorkText.title(s, isStale: stale)).font(.headline).lineLimit(1) } }
                DynamicIslandExpandedRegion(.bottom) {
                    if one { Text(WorkText.detail(s, isStale: stale)).font(.subheadline).foregroundStyle(.secondary).lineLimit(2) } else {
                        WorkColumns(state: s, isStale: stale).environment(\.colorScheme, .dark)
                    }
                }
            } compactLeading: {
                WorkFaces(state: s)
            } compactTrailing: {
                WorkTrailing(state: s, isStale: stale, width: 42).environment(\.colorScheme, .dark)
            } minimal: {
                WorkFace(bot: s.bots.first, size: 22, showsPhase: !one, isStale: stale).environment(\.colorScheme, .dark)
            }
            .widgetURL(s.link.url)
        }
    }

    private static func complete(_ context: ActivityViewContext<WorkActivityAttributes>) -> WorkState {
        let glance = SharedSpace.current.read(.glance, as: Glance.self)
        return context.state.withAvatars(from: glance?.accountId == context.attributes.accountId ? glance : nil)
    }
}
#endif
