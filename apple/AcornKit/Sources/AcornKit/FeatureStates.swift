import Foundation

/// A part of Acorn the user can turn off as a whole: on every device, and for
/// every bot. What it has stays on the server and is there again when the
/// feature comes back.
public enum Feature: String, CaseIterable, Codable, Hashable, Sendable, Identifiable {
    case routines, meetings, tasks, pages, skills, voice, channels
    public var id: String { rawValue }
}

/// Answer of `/api/features`, and the event `features.updated`.
public struct FeatureStates: Codable, Hashable, Sendable {
    /// Names, not `Feature`: a newer server may know more.
    @Lenient public var off: [String]
    public init(off: [String] = []) { self.off = off }
}

extension APIClient {
    public func features() async throws -> FeatureStates { try await request(.get, "/api/features") }
    public func setFeature(_ f: Feature, on: Bool) async throws -> FeatureStates { try await request(.patch, "/api/features", body: [f.rawValue: on]) }
}

extension AcornStore {
    /// Whether the user has this part of Acorn turned on, and this device may use it.
    public func has(_ f: Feature) -> Bool { mayUse(f) && !(featureStates?.off.contains(f.rawValue) ?? false) }

    /// What went wrong; nil when the answer came. Asked at every start, and
    /// server 0.2.0 does not have it: nothing can be turned off there.
    func loadFeatures() async -> (any Error)? {
        do { take(try await api.features()) } catch { return error as? AcornError == .olderServer ? nil : error }
        return nil
    }

    /// Kept on the device: a page that is off must not flash up at the start.
    func take(_ s: FeatureStates) {
        if featureStates != s { featureStates = s }
        UserDefaults.standard.set(s.off, forKey: Self.featuresKey(account.id))
    }

    static func featuresKey(_ account: String) -> String { "features.off." + account }

    static func keptFeatures(_ account: String) -> FeatureStates? {
        UserDefaults.standard.stringArray(forKey: featuresKey(account)).map { FeatureStates(off: $0) }
    }

    /// Turns a feature on or off everywhere. The switch moves at once and goes
    /// back when the server refuses.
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
        // What happened to it meanwhile.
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
