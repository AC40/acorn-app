import Foundation

// Data that belongs to a page (docs/PROTOCOL.md, "Page data"): tables with
// typed columns, their rows and history, and the buttons of the page.

public enum PageColumnType: String, OpenEnum, CaseIterable {
    case text, number, date, choice, checkbox, person, link
    public static var unknownValue: Self { .text }
}

/// One choice of a choice column.
public struct PageColumnOption: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    @Lenient public var name: String
    /// blue, green, yellow, purple, red or gray.
    @Lenient public var color: String
    @Lenient public var deleted: Bool

    public init(id: String, name: String, color: String = "gray", deleted: Bool = false) {
        self.id = id
        self.name = name
        self.color = color
        self.deleted = deleted
    }
}

public struct PageColumn: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    @Lenient public var name: String
    @Lenient public var type: PageColumnType
    public var unit: String?
    @Lenient public var options: [PageColumnOption]
    @Lenient public var deleted: Bool
    /// Earlier names; blocks of a page may still use them.
    @Lenient public var was: [String]

    public init(id: String, name: String, type: PageColumnType = .text, unit: String? = nil, options: [PageColumnOption] = [],
                deleted: Bool = false, was: [String] = []) {
        self.id = id
        self.name = name
        self.type = type
        self.unit = unit
        self.options = options
        self.deleted = deleted
        self.was = was
    }

    public var liveOptions: [PageColumnOption] { options.filter { !$0.deleted } }
    public func option(_ id: String?) -> PageColumnOption? { id.flatMap { id in options.first { $0.id == id } } }
}

/// A table of a page.
public struct PageCollection: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    @Lenient public var pageId: String
    @Lenient public var botId: String
    @Lenient public var name: String
    @Lenient public var title: String
    @Lenient public var columns: [PageColumn]
    /// Goes up by one with every change.
    @Lenient public var rev: Int
    @Lenient public var rowCount: Int
    @Lenient public var deleted: Bool

    public init(id: String, pageId: String, botId: String = "", name: String, title: String, columns: [PageColumn], rev: Int = 1,
                rowCount: Int = 0, deleted: Bool = false) {
        self.id = id
        self.pageId = pageId
        self.botId = botId
        self.name = name
        self.title = title
        self.columns = columns
        self.rev = rev
        self.rowCount = rowCount
        self.deleted = deleted
    }

    public var liveColumns: [PageColumn] { columns.filter { !$0.deleted } }
}

/// The value of a cell as it is stored: text, a number or `true`. An empty
/// cell has no value.
public typealias PageCells = [String: JSONValue]

extension JSONValue {
    /// No value for JSON `null`. (`x.isNull ? nil : x` is a trap: `nil` is
    /// itself a JSONValue there.)
    var orNil: JSONValue? {
        if isNull { return Optional<JSONValue>.none }
        return self
    }
}

public struct PageDataRow: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    @Lenient public var version: Int
    /// By column id.
    @Lenient public var cells: PageCells
    @Lenient public var position: Double
    public var updatedAt: Date?
    public var updatedBy: Author?

    public init(id: String, version: Int = 1, cells: PageCells, position: Double = 0, updatedAt: Date? = nil, updatedBy: Author? = nil) {
        self.id = id
        self.version = version
        self.cells = cells
        self.position = position
        self.updatedAt = updatedAt
        self.updatedBy = updatedBy
    }
}

/// One entry of a table's history.
public struct PageDataChange: Codable, Hashable, Identifiable, Sendable {
    public struct Detail: Codable, Hashable, Sendable {
        @Lenient public var rowId: String
        @Lenient public var row: String
        @Lenient public var column: String
        @Lenient public var from: String
        @Lenient public var to: String
    }

    public var id: String
    @Lenient public var rev: Int
    /// create, add, update, delete, columns, drop or undo.
    @Lenient public var kind: String
    public var author: Author?
    /// "page": a script of an HTML page made it.
    public var via: String?
    @Lenient public var summary: String
    @Lenient public var rows: Int
    @Lenient public var details: [Detail]
    public var createdAt: Date
    public var undoOf: String?
    public var undoneBy: String?

    public var canUndo: Bool { undoneBy == nil && kind != "create" }
}

/// `page.data`, and the answer to every change.
public struct PageDataEvent: Codable, Hashable, Sendable {
    public var pageId: String
    public var collection: PageCollection
    public var change: PageDataChange?
    @Lenient public var rows: [PageDataRow]
    @Lenient public var removed: [String]
    /// Too much changed to send: read the table again.
    @Lenient public var reload: Bool
    /// After an undo: values that were left alone, because they changed again.
    public var kept: Int?

    public init(pageId: String, collection: PageCollection, change: PageDataChange? = nil, rows: [PageDataRow] = [], removed: [String] = [], reload: Bool = false) {
        self.pageId = pageId
        self.collection = collection
        self.change = change
        self.rows = rows
        self.removed = removed
        self.reload = reload
    }
}

public enum PageRunState: String, OpenEnum {
    case running, done, failed
    public static var unknownValue: Self { .done }
}

/// `page.action`: one press of a page button.
public struct PageActionRun: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var pageId: String
    public var key: String
    @Lenient public var kind: String
    @Lenient public var state: PageRunState
    public var detail: String?
    public var startedAt: Date
    public var finishedAt: Date?
}

/// A button of a page.
public struct PageAction: Codable, Hashable, Identifiable, Sendable {
    public var key: String
    /// The name in an HTML page's list.
    public var name: String?
    @Lenient public var label: String
    @Lenient public var kind: String
    @Lenient public var target: String
    @Lenient public var primary: Bool
    /// What a press does, in words for the user.
    @Lenient public var does: String
    /// Why it cannot run.
    public var problem: String?
    /// The user agreed once to what it does.
    @Lenient public var confirmed: Bool
    public var run: PageActionRun?
    public var id: String { key }
}

public struct PageDataOverview: Codable, Sendable {
    @Lenient public var collections: [PageCollection]
    @Lenient public var actions: [PageAction]
    public var problem: String?
}

public struct PageCollectionContent: Codable, Sendable {
    public var collection: PageCollection
    @Lenient public var rows: [PageDataRow]
}

public struct PageRowAdd: Encodable, Sendable {
    public var id: String?
    public var cells: PageCells
    public var after: String?
    public var first: Bool?
    public init(id: String? = nil, cells: PageCells, after: String? = nil, first: Bool? = nil) {
        self.id = id
        self.cells = cells
        self.after = after
        self.first = first
    }
}

public struct PageRowEdit: Encodable, Sendable {
    public var id: String
    public var version: Int?
    /// `null` empties a cell.
    public var cells: PageCells?
    public var after: String?
    public var before: String?
    public var first: Bool?
    public init(id: String, version: Int? = nil, cells: PageCells? = nil, after: String? = nil, before: String? = nil, first: Bool? = nil) {
        self.id = id
        self.version = version
        self.cells = cells
        self.after = after
        self.before = before
        self.first = first
    }
}

extension APIClient {
    private func dataPath(_ page: String, _ table: String? = nil, _ rest: String = "") -> String {
        "/api/pages/\(Self.esc(page))/data" + (table.map { "/" + Self.esc($0) } ?? "") + rest
    }

    public func pageData(_ page: String) async throws -> PageDataOverview { try await request(.get, dataPath(page)) }
    /// `limit`: only the first rows (an older server sends all).
    public func pageTable(_ page: String, _ table: String, limit: Int? = nil) async throws -> PageCollectionContent {
        try await request(.get, dataPath(page, table), query: limit.map { [URLQueryItem(name: "limit", value: String($0))] } ?? [])
    }

    public func addPageRows(_ page: String, _ table: String, _ rows: [PageRowAdd], via: String? = nil) async throws -> PageDataEvent {
        struct Body: Encodable { var rows: [PageRowAdd]; var via: String? }
        return try await request(.post, dataPath(page, table, "/rows"), body: Body(rows: rows, via: via))
    }

    public func editPageRows(_ page: String, _ table: String, _ rows: [PageRowEdit], via: String? = nil) async throws -> PageDataEvent {
        struct Body: Encodable { var rows: [PageRowEdit]; var via: String? }
        return try await request(.patch, dataPath(page, table, "/rows"), body: Body(rows: rows, via: via))
    }

    public func deletePageRows(_ page: String, _ table: String, ids: [String], via: String? = nil) async throws -> PageDataEvent {
        struct Body: Encodable { var ids: [String]; var via: String? }
        return try await request(.post, dataPath(page, table, "/rows/delete"), body: Body(ids: ids, via: via))
    }

    public func deletePageTable(_ page: String, _ table: String) async throws -> PageDataEvent {
        try await request(.delete, dataPath(page, table))
    }

    public func pageDataChanges(_ page: String, _ table: String, before: Int? = nil, limit: Int = 50) async throws -> [PageDataChange] {
        var q = [URLQueryItem(name: "limit", value: "\(limit)")]
        if let before { q.append(URLQueryItem(name: "before", value: "\(before)")) }
        return try await request(.get, dataPath(page, table, "/changes"), query: q, as: FlexibleList<PageDataChange>.self).items
    }

    public func undoPageData(_ page: String, _ table: String, change: String?) async throws -> PageDataEvent {
        struct Body: Encodable { var changeId: String? }
        return try await request(.post, dataPath(page, table, "/undo"), body: Body(changeId: change))
    }

    public func runPageAction(_ page: String, _ key: String, confirm: Bool) async throws -> PageActionRun {
        struct Body: Encodable { var confirm: Bool }
        return try await request(.post, "/api/pages/\(Self.esc(page))/actions/\(Self.esc(key))/run", body: Body(confirm: confirm))
    }
}
