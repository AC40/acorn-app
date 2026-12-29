import Foundation

public enum PageRunState: String, OpenEnum {
    case running, done, failed
    public static var unknownValue: Self { .done }
}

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

public struct PageAction: Codable, Hashable, Identifiable, Sendable {
    public var key: String
    public var name: String?
    @Lenient public var label: String
    @Lenient public var kind: String
    @Lenient public var target: String
    @Lenient public var primary: Bool
    @Lenient public var does: String
    public var problem: String?
    @Lenient public var confirmed: Bool
    public var run: PageActionRun?
    public var id: String { key }
}

public struct PageActionList: Codable, Sendable {
    @Lenient public var actions: [PageAction]
    public var problem: String?
}

extension APIClient {
    public func pageActions(_ page: String) async throws -> PageActionList { try await request(.get, "/api/pages/\(Self.esc(page))/data") }

    public func runPageAction(_ page: String, _ key: String, confirm: Bool) async throws -> PageActionRun {
        struct Body: Encodable { var confirm: Bool }
        return try await request(.post, "/api/pages/\(Self.esc(page))/actions/\(Self.esc(key))/run", body: Body(confirm: confirm))
    }
}
