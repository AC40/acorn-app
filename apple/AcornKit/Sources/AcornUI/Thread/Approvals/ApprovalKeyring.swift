import SwiftUI

@MainActor @Observable
final class ApprovalKeyring {
    struct Place: Equatable {
        var page: UUID
        var request: String
    }

    struct Page: Equatable {
        var id: UUID
        var isBesideChat = false
        var own: [String] = []
        var fromTasks: String?
        var isOn: @MainActor () -> Bool = { true }

        static func == (a: Page, b: Page) -> Bool {
            a.id == b.id && a.isBesideChat == b.isBesideChat && a.own == b.own && a.fromTasks == b.fromTasks
        }
    }

    private var pages: [Page] = []
    private var held: Place?
    private(set) var readAlone: Set<String> = []

    var holder: Place? {
        let shown = pages.filter { $0.isOn() }.sorted { !$0.isBesideChat && $1.isBesideChat }
        let places = shown.flatMap { p in p.own.map { Place(page: p.id, request: $0) } }
            + shown.compactMap { p in p.fromTasks.map { Place(page: p.id, request: $0) } }
        return places.first { $0 == held } ?? places.first
    }

    func show(_ page: Page) {
        let before = holder
        let isNew = !pages.contains { $0.id == page.id && $0.isOn() }
        pages.removeAll { $0.id == page.id }
        pages.append(page)
        if isNew, page.isBesideChat, let first = page.own.first, before.map(isFromTasks) ?? true { held = Place(page: page.id, request: first) }
        held = holder
    }

    func leave(_ page: UUID) {
        pages.removeAll { $0.id == page }
        held = holder
    }

    func read(_ request: String, on page: UUID) {
        held = Place(page: page, request: request)
    }

    func keepAlone(_ request: String) {
        if !readAlone.contains(request) { readAlone.insert(request) }
    }

    private func isFromTasks(_ place: Place) -> Bool {
        pages.contains { $0.id == place.page && $0.fromTasks == place.request }
    }
}
