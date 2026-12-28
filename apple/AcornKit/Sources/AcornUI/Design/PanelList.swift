import SwiftUI

nonisolated struct PanelListPlan: Equatable {
    static let folded = 3
    static let opened = 10

    var count: Int
    var isOpen: Bool

    var shown: Int { !folds ? count : min(count, isOpen ? Self.opened : Self.folded) }
    var folds: Bool { count > Self.folded + 1 }
    var more: Int { min(count, Self.opened) - Self.folded }
    var leadsOn: Bool { isOpen && count > Self.opened }
}

struct PanelList<Item: Identifiable, Row: View>: View {
    var items: [Item]
    var all: PanelLink?
    var dividerInset: CGFloat?
    @ViewBuilder var row: (Item) -> Row
    @State private var isOpen = false
    @Environment(\.groupInset) private var groupInset

    private var plan: PanelListPlan { PanelListPlan(count: items.count, isOpen: isOpen) }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(Array(items.prefix(plan.shown).enumerated()), id: \.element.id) { index, item in
                VStack(alignment: .leading, spacing: 0) {
                    if let dividerInset, index > 0 { RowDivider(inset: dividerInset) }
                    row(item)
                }
                .transition(.reveal)
            }
            if plan.folds {
                FoldRow(title: isOpen ? String(localized: "Show Less") : String(localized: "Show \(plan.more) More"), isOpen: isOpen, inset: Space.m, vertical: Self.foldRoom) {
                    Motion.toggle(opening: !isOpen) { isOpen.toggle() }
                }
            }
            if plan.leadsOn, let all {
                FoldRow(title: all.help, inset: Space.m, vertical: Self.foldRoom, action: all.run).transition(.reveal)
            }
        }
        #if os(macOS)
        .padding(.horizontal, -groupInset)
        #else
        .environment(\.groupInset, 0)
        #endif
    }

    #if os(macOS)
    private static var foldRoom: CGFloat { 7 }
    #else
    private static var foldRoom: CGFloat { 12 }
    #endif
}
