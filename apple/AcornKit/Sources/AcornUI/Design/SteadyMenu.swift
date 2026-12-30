import SwiftUI
#if os(macOS)
import AppKit
#endif

extension View {
    func steadyMenu<Items: View>(@ViewBuilder items: @escaping () -> Items) -> some View {
        #if os(macOS)
        contextMenu { SteadyItems(items: items) }
        #else
        contextMenu(menuItems: items)
        #endif
    }
}

struct SteadyItems<Items: View>: View {
    private let items: () -> Items
    #if os(macOS)
    private let shared = MenuTracking.shared
    @Environment(\.menuTracking) private var own
    @State private var kept = KeptItems<Items>()
    #endif

    init(@ViewBuilder items: @escaping () -> Items) { self.items = items }

    var body: some View {
        #if os(macOS)
        kept.drawn(items, own ?? shared).equatable()
        #else
        items()
        #endif
    }
}

#if os(macOS)
extension EnvironmentValues {
    @Entry var menuTracking: MenuTracking?
}

private final class KeptItems<Items: View> {
    private var last: DrawnItems<Items>?
    private var count = 0

    func drawn(_ make: () -> Items, _ tracking: MenuTracking) -> DrawnItems<Items> {
        _ = tracking.closings
        if tracking.isOnScreen, let last { return last }
        count += 1
        let new = DrawnItems(number: count, items: make())
        last = new
        return new
    }
}

private struct DrawnItems<Items: View>: View, Equatable {
    var number: Int
    var items: Items

    var body: some View { items }

    nonisolated static func == (a: Self, b: Self) -> Bool { a.number == b.number }
}

@Observable
final class MenuTracking {
    static let shared = MenuTracking()

    private(set) var closings = 0
    @ObservationIgnored private var isOpen = false
    @ObservationIgnored private(set) var isOnScreen = false
    @ObservationIgnored private var menus: Set<ObjectIdentifier> = []
    @ObservationIgnored private var closesUnlessTracked: Timer?
    @ObservationIgnored private let longestSilence: TimeInterval

    init(center: NotificationCenter = .default, longestSilence: TimeInterval = 0.5) {
        self.longestSilence = longestSilence
        center.addObserver(self, selector: #selector(began), name: NSMenu.didBeginTrackingNotification, object: nil)
        center.addObserver(self, selector: #selector(ended), name: NSMenu.didEndTrackingNotification, object: nil)
    }

    @objc private func began(_ note: Notification) {
        guard let menu = note.object as? NSMenu, !Self.isInMenuBar(menu) else { return }
        menus.insert(ObjectIdentifier(menu))
        guard !isOpen else { return }
        isOpen = true
        RunLoop.main.perform(inModes: [.common, .eventTracking]) { MainActor.assumeIsolated { self.showed() } }
        let timer = Timer(timeInterval: longestSilence, target: self, selector: #selector(letGo), userInfo: nil, repeats: false)
        RunLoop.main.add(timer, forMode: .default)
        closesUnlessTracked = timer
    }

    func showed() { isOnScreen = isOpen }

    @objc private func ended(_ note: Notification) {
        guard let menu = note.object as? NSMenu, menus.remove(ObjectIdentifier(menu)) != nil, menus.isEmpty else { return }
        letGo()
    }

    @objc private func letGo() {
        closesUnlessTracked?.invalidate()
        closesUnlessTracked = nil
        menus = []
        isOnScreen = false
        guard isOpen else { return }
        isOpen = false
        closings += 1
    }

    private static func isInMenuBar(_ menu: NSMenu) -> Bool {
        var root = menu
        while let above = root.supermenu { root = above }
        return root === NSApplication.shared.mainMenu
    }
}
#endif
