import Foundation

public struct LinkPreview: Codable, Hashable, Sendable {
    public var url: String
    public var title: String
    @Lenient public var site: String
    public var description: String?
    public var icon: String?

    public struct Settings: Codable, Sendable {
        public var enabled: Bool
        public init(enabled: Bool) { self.enabled = enabled }
    }
}
