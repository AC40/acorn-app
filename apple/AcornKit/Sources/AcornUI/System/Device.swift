import SwiftUI
#if canImport(UIKit)
import UIKit
#else
import AppKit
#endif

enum Haptics {
    static func tap() {
        #if os(iOS)
        UIImpactFeedbackGenerator(style: .light).impactOccurred()
        #endif
    }
    static func press() {
        #if os(iOS)
        UIImpactFeedbackGenerator(style: .medium).impactOccurred()
        #endif
    }
    static func soft() {
        #if os(iOS)
        UIImpactFeedbackGenerator(style: .soft).impactOccurred(intensity: 0.7)
        #endif
    }
    static func success() {
        #if os(iOS)
        UINotificationFeedbackGenerator().notificationOccurred(.success)
        #endif
    }
    static func warning() {
        #if os(iOS)
        UINotificationFeedbackGenerator().notificationOccurred(.warning)
        #endif
    }
    static func error() {
        #if os(iOS)
        UINotificationFeedbackGenerator().notificationOccurred(.error)
        #endif
    }
    static func selection() {
        #if os(iOS)
        UISelectionFeedbackGenerator().selectionChanged()
        #endif
    }
}

enum PlatformTouch {
    #if os(iOS)
    static let isTouch = true
    #else
    static let isTouch = false
    #endif
}

enum Keyboard {
    @MainActor static func dismiss() {
        #if os(iOS)
        UIApplication.shared.sendAction(#selector(UIResponder.resignFirstResponder), to: nil, from: nil, for: nil)
        #endif
    }
}

enum Clipboard {
    static func copy(_ text: String) {
        #if os(iOS)
        UIPasteboard.general.string = text
        #else
        ComposerPasteboard.current.clearContents()
        ComposerPasteboard.current.setString(text, forType: .string)
        #endif
    }
    static func copy(_ picture: Drawing) {
        guard let png = picture.png else { return }
        #if os(iOS)
        UIPasteboard.general.setData(png, forPasteboardType: "public.png")
        #else
        ComposerPasteboard.current.clearContents()
        ComposerPasteboard.current.setData(png, forType: .png)
        #endif
    }
}
