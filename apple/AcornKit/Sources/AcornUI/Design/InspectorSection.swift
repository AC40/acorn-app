import SwiftUI

struct PanelLink {
    var words: String
    var help: String
    var symbol: String
    var run: () -> Void

    init(_ words: String, help: String, symbol: String = "arrow.up.right", run: @escaping () -> Void) {
        self.words = words
        self.help = help
        self.symbol = symbol
        self.run = run
    }
}

struct PanelFold {
    var id: String
    var count: Int?
    var whenEmpty: String
}

struct InspectorSection<Content: View>: View {
    var title: String
    var link: PanelLink?
    var fold: PanelFold?
    var content: Content
    @AppStorage private var keepsFolded: Bool
    @State private var foldedByHand: Bool?

    init(_ title: String, link: PanelLink? = nil, fold: PanelFold? = nil, @ViewBuilder content: () -> Content) {
        self.title = title
        self.link = link
        self.fold = fold
        self.content = content()
        _keepsFolded = AppStorage(wrappedValue: false, "panelFolded." + (fold?.id ?? "none"))
    }

    private var isFolded: Bool { foldedByHand ?? keepsFolded }

    private func toggleFold() {
        let folds = !isFolded
        Motion.toggle(opening: !folds) { foldedByHand = folds }
        keepsFolded = folds
    }

    private var isEmpty: Bool { fold?.count == 0 }

    var body: some View {
        #if os(iOS)
        VStack(alignment: .leading, spacing: 8) {
            header.padding(.horizontal, PageMetrics.labelInset)
            VStack(alignment: .leading, spacing: 10) {
                if isEmpty, let fold { Text(fold.whenEmpty).font(.acornCallout).foregroundStyle(AcornColor.inkTertiary) } else { content }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(PageMetrics.rowInset)
            .acornGroup()
        }
        #else
        VStack(alignment: .leading, spacing: 4) {
            header
            if !isEmpty, fold == nil || !isFolded {
                VStack(alignment: .leading, spacing: 8) { content }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .transition(.reveal)
            }
        }
        .onChange(of: keepsFolded) { foldedByHand = nil }
        #endif
    }

    #if os(iOS)
    private var header: some View {
        HStack {
            Text(title).acornSectionLabel()
            Spacer()
            if let link { Button(link.words, action: link.run).buttonStyle(.acornLink) }
        }
    }
    #else
    private var header: some View {
        HStack(spacing: 6) {
            Group {
                if let fold, !isEmpty {
                    SidebarFoldHeader(title: title, folded: isFolded, identifier: "panel." + fold.id,
                                      toggle: toggleFold) { CountBadge(fold.count ?? 0, .quiet) }
                } else {
                    Text(title).lineLimit(1).accessibilityAddTraits(.isHeader)
                }
            }
            .font(.acornPartHeader).foregroundStyle(AcornColor.inkTertiary)
            Spacer(minLength: 8)
            if isEmpty, let fold {
                Text(fold.whenEmpty).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).lineLimit(1)
            } else if let link {
                Button(action: link.run) { Image(systemName: link.symbol) }
                    .buttonStyle(.acornIcon(size: PanelMetrics.control, isQuiet: true))
                    .help(link.help)
                    .accessibilityLabel(link.help)
            }
        }
        .frame(minHeight: textScaled(PanelMetrics.control))
    }
    #endif
}

nonisolated enum PanelMetrics {
    static let icon: CGFloat = 32
    static let control: CGFloat = 24
    static let gap: CGFloat = 10
    static let rowIcon: CGFloat = 20
    static let rowGap: CGFloat = 8
    #if os(iOS)
    static let rowRoom: CGFloat = 9
    #else
    static let rowRoom: CGFloat = 6
    #endif
}

struct PanelFact<Icon: View, Words: View, Control: View>: View {
    @ViewBuilder var icon: Icon
    @ViewBuilder var words: Words
    @ViewBuilder var control: Control

    var body: some View {
        HStack(spacing: PanelMetrics.gap) {
            icon.frame(width: textScaled(PanelMetrics.icon))
            words.frame(maxWidth: .infinity, alignment: .leading)
            control
        }
        .frame(minHeight: textScaled(30))
    }
}

struct PanelFactLine: View {
    var title: String
    var detail: String

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 0) {
            Text(title).fontWeight(.semibold).foregroundStyle(AcornColor.ink).layoutPriority(1)
            if !detail.isEmpty { Text(verbatim: " · " + detail).foregroundStyle(AcornColor.inkSecondary) }
        }
        .font(.acornCallout).lineLimit(1)
    }
}

struct PaneHead<Words: View, Controls: View>: View {
    var closes: String
    var onLeave: () -> Void
    @ViewBuilder var words: Words
    @ViewBuilder var controls: Controls
    @Environment(AppModel.self) private var app

    private var under: String? { app.showsInspector ? app.currentChat?.name : nil }

    var body: some View {
        PanelFact {
            Button(action: onLeave) { Image(systemName: under == nil ? "xmark" : "chevron.left") }
                .buttonStyle(.acornIcon(size: PanelMetrics.control))
                .help(under.map { String(localized: "Back to \($0)") } ?? String(localized: "Close"))
                .accessibilityLabel(under == nil ? String(localized: "Close") : String(localized: "Back"))
                .accessibilityIdentifier(closes)
        } words: {
            words
        } control: {
            HStack(spacing: 2) { controls }
        }
        .padding(.horizontal, 16).padding(.top, 16).padding(.bottom, 6)
    }
}
