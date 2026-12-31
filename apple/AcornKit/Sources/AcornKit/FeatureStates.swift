import Foundation

public enum Feature: String, CaseIterable, Codable, Hashable, Sendable, Identifiable {
    case routines, meetings, tasks, pages, skills, voice, channels
    public var id: String { rawValue }
}

public struct FeatureStates: Codable, Hashable, Sendable {
    @Lenient public var off: [String]
    public init(off: [String] = []) { self.off = off }
}

extension APIClient {
    public func features() async throws -> FeatureStates { try await request(.get, "/api/features") }
    public func setFeature(_ f: Feature, on: Bool) async throws -> FeatureStates { try await request(.patch, "/api/features", body: [f.rawValue: on]) }
}

extension AcornStore {
    public func has(_ f: Feature) -> Bool { mayUse(f) && !(featureStates?.off.contains(f.rawValue) ?? false) }

    func loadFeatures() async -> (any Error)? {
        do { take(try await api.features()) } catch { return (error as? AcornError)?.isVersionMismatch == true ? nil : error }
        return nil
    }

    func take(_ s: FeatureStates) {
        if featureStates != s { featureStates = s }
        UserDefaults.standard.set(s.off, forKey: Self.featuresKey(account.id))
    }

    static func featuresKey(_ account: String) -> String { "features.off." + account }

    static func keptFeatures(_ account: String) -> FeatureStates? {
        UserDefaults.standard.stringArray(forKey: featuresKey(account)).map { FeatureStates(off: $0) }
    }

    public func setFeature(_ f: Feature, on: Bool) async throws {
        let before = featureStates
        var off = (before?.off ?? []).filter { $0 != f.rawValue }
        if !on { off.append(f.rawValue) }
        featureStates = FeatureStates(off: off)
        do { take(try await api.setFeature(f, on: on)) } catch {
            featureStates = before
            throw error
        }
        guard on else { return }
        switch f {
        case .routines: await refreshRoutines()
        case .tasks: await refreshTasks()
        case .pages: await refreshPages()
        case .skills: await refreshSkills()
        case .channels: await refreshChannels()
        case .meetings: await meetings.load()
        case .voice: break
        }
    }
}
