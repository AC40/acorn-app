import AcornKit
import SwiftUI
@testable import AcornUI

/// What a see-through window shows where no window is on screen: previews
/// and offscreen renders. A soft picture like a blurred desktop under glass.
struct GlassStandIn: View {
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        let dark = scheme == .dark
        ZStack {
            (dark ? Color.rgb(0x1B1D22) : Color.rgb(0xE9ECF1))
            LinearGradient(colors: [Color.rgb(0x5B8DEF).opacity(dark ? 0.20 : 0.16), .clear, Color.rgb(0xE58FB7).opacity(dark ? 0.14 : 0.13)],
                           startPoint: .topLeading, endPoint: .bottomTrailing)
            RadialGradient(colors: [Color.rgb(0x58C7B0).opacity(dark ? 0.14 : 0.14), .clear],
                           center: .init(x: 0.85, y: 0.1), startRadius: 0, endRadius: 520)
        }
    }
}

/// The app as a picture taken off screen can show it.
struct FlatRoot: View {
    @Environment(AppModel.self) private var app

    var body: some View {
        #if os(macOS)
        if let store = app.store { FlatWindow().environment(store) }
        #else
        AcornRootView()
        #endif
    }
}

#if os(macOS)
/// The main window as plain panes. The system's sidebar, toolbar and side
/// panel do not draw in a picture taken off screen.
struct FlatWindow: View {
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @State private var size = CGSize(width: 1240, height: 820)

    var body: some View {
        HStack(spacing: 0) {
            Sidebar().frame(width: 260).background(AcornColor.pane)
            Divider()
            if let chat = app.currentChat {
                VStack(spacing: 0) {
                    title(chat)
                        .frame(maxWidth: .infinity).frame(height: 52)
                        .overlay(alignment: .trailing) { if !app.showsSidePanel { detailsSwitch } }
                    Divider()
                    MainChrome { ChatPage(id: chat.id).id(chat.id) }
                }
                if let panel = app.panel {
                    Divider()
                    PanelView(content: panel).frame(width: 400)
                } else if app.showsInspector {
                    Divider()
                    VStack(spacing: 0) {
                        detailsSwitch.frame(maxWidth: .infinity, alignment: .trailing).frame(height: 52)
                        ChatInspector(chat: chat)
                    }
                    .frame(width: 300).background(AcornColor.pane)
                }
            } else {
                VStack(spacing: 0) {
                    Color.clear.frame(height: 52)
                    MainChrome { page.frame(minWidth: 0, maxWidth: .infinity) }
                }
            }
        }
        .background { if AcornTheme.current.isTranslucent { GlassStandIn() } }
        .acornWindowBackground()
        .background { WindowSizeReader { size = $0 } }
        // Loads the meetings, for the number in the sidebar.
        .meetingSheets(app, store: store)
        .overlay { PaletteHost() }
        .environment(\.macWindowSize, size)
        .acornThemed()
    }

    private func title(_ chat: ChatEntry) -> some View {
        HStack(spacing: 10) {
            MacChatTitle(chat: chat).padding(.horizontal, 10).padding(.vertical, 5).acornPill(AcornColor.raised)
            if case .group(let group) = chat { MemberFaces(group: group) }
        }
    }

    private var detailsSwitch: some View {
        Image(systemName: "sidebar.trailing")
            .foregroundStyle(app.showsSidePanel ? AcornColor.accent : AcornColor.inkSecondary)
            .frame(width: 32, height: 28)
            .background(app.showsSidePanel ? AcornColor.accentSoft : .clear, in: Capsule())
            .accessibilityHidden(true)
            .padding(.trailing, 16)
    }

    @ViewBuilder private var page: some View {
        switch app.selection {
        case .library(let page): LibraryPageView(page: page)
        case .page(let id): PageView(pageId: id)
        case .meeting(let id): MeetingView(meetingId: id)
        case .bot, .group: ChatNotFound()
        case .inbox, nil: InboxView()
        }
    }
}
#endif
