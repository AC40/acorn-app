import Foundation
import Observation

extension AcornStore {
    // MARK: Pages

    public func page(_ id: String?) -> Page? {
        guard let id else { return nil }
        return pages.first { $0.id == id }
    }

    /// Tells the caller when it fails; `refreshPages` reports it in the app.
    public func loadPages() async throws { try await readList({ try await self.api.pages() }) { self.take(pages: $0) } }

    public func refreshPages() async {
        await refresh({ try await self.api.pages() }) { self.take(pages: $0) }
    }

    /// A page with its content (and the list brought up to date with it).
    public func loadPage(_ id: String) async throws -> Page {
        do {
            let p = try await api.page(id)
            upsertPage(p.summary)
            return p
        } catch let e as AcornError where e.status == 404 {
            pages.removeAll { $0.id == id }
            deletedPages.insert(id)
            throw e
        }
    }

    public func deletePage(_ id: String) async throws {
        try await api.deletePage(id)
        pages.removeAll { $0.id == id }
        deletedPages.insert(id)
    }

    @discardableResult
    public func restorePage(_ id: String, version: Int) async throws -> Page {
        let p = try await api.restorePage(id, version: version)
        upsertPage(p.summary)
        return p
    }

    func upsertPage(_ page: Page) {
        var p = page
        p.content = nil
        deletedPages.remove(p.id)
        // An event can come after the answer that already carried a newer version.
        if let known = pages.first(where: { $0.id == p.id }), known.version > p.version { return }
        pages.upsert(p)
        pages.sort { $0.updatedAt > $1.updatedAt }
    }
}
