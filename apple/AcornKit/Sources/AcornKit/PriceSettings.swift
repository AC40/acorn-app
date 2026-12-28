import Foundation

public struct PriceSettings: Codable, Hashable, Sendable {
    @Lenient public var refresh: Bool
    public var asOf: String?

    public init(refresh: Bool, asOf: String? = nil) {
        self.refresh = refresh
        self.asOf = asOf
    }
}

extension AcornStore {
    public func priceSettings() async throws -> PriceSettings { try await api.request(.get, "/api/usage/prices") }

    public func savePriceSettings(_ s: PriceSettings) async throws -> PriceSettings {
        try await api.request(.put, "/api/usage/prices", body: s)
    }
}
