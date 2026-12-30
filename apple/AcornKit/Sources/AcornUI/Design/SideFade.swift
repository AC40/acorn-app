import SwiftUI

struct SideFade: ViewModifier {
    @State private var hasMore = false

    nonisolated static func hasMore(offset: CGFloat, shown: CGFloat, whole: CGFloat) -> Bool { offset + shown < whole - 4 }

    func body(content: Content) -> some View {
        content
            .onScrollGeometryChange(for: Bool.self) {
                Self.hasMore(offset: $0.contentOffset.x, shown: $0.containerSize.width, whole: $0.contentSize.width)
            } action: { _, more in hasMore = more }
            .mask {
                HStack(spacing: 0) {
                    Color.black
                    LinearGradient(colors: [.black, .black.opacity(hasMore ? 0.1 : 1)], startPoint: .leading, endPoint: .trailing).frame(width: 28)
                }
                .animation(Motion.fade, value: hasMore)
            }
    }
}

extension View {
    func fadesWhereMoreFollows() -> some View { modifier(SideFade()) }
}
