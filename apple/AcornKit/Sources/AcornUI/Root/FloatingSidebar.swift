#if os(macOS)
import AppKit
import SwiftUI

struct FloatingSidebar: ViewModifier {
    @Environment(AppModel.self) private var app
    @Environment(\.macWindowSize) private var window

    private var width: CGFloat { min(MacMainView.panel(260), window.width - 2 * MacMainView.sidebarMargin) }

    func body(content: Content) -> some View {
        content
            .overlay(alignment: .leading) {
                ZStack(alignment: .leading) {
                    if app.floatsSidebar {
                        ClickBeside { app.floatsSidebar = false }.ignoresSafeArea()
                            .accessibilityElement()
                            .accessibilityLabel("Close sidebar")
                            .accessibilityAddTraits(.isButton)
                            .accessibilityAction { app.floatsSidebar = false }
                            .accessibilityIdentifier("sidebar.beside")
                        Sidebar()
                            .scrollContentBackground(.hidden)
                            .frame(width: width)
                            .clipShape(RoundedRectangle(cornerRadius: Radius.panel, style: .continuous))
                            .acornFloating(radius: Radius.panel)
                            .padding([.leading, .bottom], MacMainView.sidebarMargin)
                            .accessibilityElement(children: .contain)
                            .accessibilityIdentifier("sidebar.floating")
                            .transition(.floatInFromLeading)
                    }
                }
                .animation(app.floatsSidebar ? Motion.enter : Motion.exit, value: app.floatsSidebar)
            }
            .onChange(of: app.selection) { if NSApp.currentEvent?.type != .keyDown { app.floatsSidebar = false } }
            .onChange(of: app.floatsSidebar) { if app.floatsSidebar { app.floatsDetails = false } }
            .onChange(of: app.floatsDetails) { if app.floatsDetails { app.floatsSidebar = false } }
    }
}

extension View {
    func floatingSidebar() -> some View { modifier(FloatingSidebar()) }
}
#endif
