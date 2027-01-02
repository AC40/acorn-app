import SwiftUI

extension EnvironmentValues {
    @Entry var lateClickPause = Duration.milliseconds(500)
}

extension View {
    func ignoresLateClicks(after change: some Hashable) -> some View { modifier(IgnoresLateClicks(change: AnyHashable(change))) }
}

private struct IgnoresLateClicks: ViewModifier {
    var change: AnyHashable
    @Environment(\.approvalKeys) private var keys
    @Environment(\.pageVisit) private var visit
    @Environment(\.lateClickPause) private var pause
    @State private var settled: Moment?

    private struct Moment: Equatable {
        var change: AnyHashable
        var page: Set<String>
        var visit: Int
    }

    func body(content: Content) -> some View {
        let now = Moment(change: change, page: Set(keys.page), visit: visit?.number ?? 0)
        content
            .overlay {
                if settled != now { Color.clear.contentShape(Rectangle()).onTapGesture {}.accessibilityHidden(true) }
            }
            .task(id: now) {
                settled = nil
                try? await Task.sleep(for: pause)
                if !Task.isCancelled { settled = now }
            }
    }
}
