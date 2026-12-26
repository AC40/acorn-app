import Foundation

/// `GET/PUT /api/usage/prices`: where the server's prices of models come from.
public struct PriceSettings: Codable, Hashable, Sendable {
    /// Asks a public list for new prices once a day.
    @Lenient public var refresh: Bool
    /// "2026-12-24": the day of the prices in use.
    public var asOf: String?

    public init(refresh: Bool, asOf: String? = nil) {
        self.refresh = refresh
        self.asOf = asOf
    }
}

extension AcornStore {
    public func priceSettings() async throws -> PriceSettings { try await api.request(.get, "/api/usage/prices") }

    public func savePriceSettings(_ s: PriceSettings) async throws -> PriceSettings {
        do { return try await api.request(.put, "/api/usage/prices", body: s) } catch { throw AcornError.from(error) }
    }
}
