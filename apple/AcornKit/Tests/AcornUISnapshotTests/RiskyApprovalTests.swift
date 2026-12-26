import AcornFixtures
import AcornKit
import Foundation
import Testing
@testable import AcornUI

@Suite("Face ID for high-risk requests")
struct RiskyApprovalTests {
    private func make(on: Bool = true, _ result: AuthResult = .passed) -> (AppModel, SystemHub, FakeAuthenticator, ApprovalRequest) {
        let space = SharedSpace(root: FileManager.default.temporaryDirectory.appendingPathComponent("acorn-risky-\(UUID().uuidString)"))
        var lock = AppLockSettings()
        lock.confirmsRisky = on
        space.write(SharedSettings(lock: lock), to: .settings)
        let auth = FakeAuthenticator(answers: result), app = AppModel(store: Fixtures.store())
        let hub = SystemHub(space: space, shared: nil, authenticator: auth, transport: FixtureTransport())
        hub.start(app: app, covers: false)
        var request = Fixtures.approvals.first { $0.isPermission }!
        request.risk = .high
        return (app, hub, auth, request)
    }

    private func code(_ work: () async throws -> Void) async -> String? {
        do { try await work(); return nil } catch { return AcornError.from(error).code }
    }

    @Test func aYesNeedsTheOwnerAndANoDoesNot() async {
        let (app, hub, auth, risky) = make(.cancelled)
        let store = app.store!
        #expect(await code { try await store.decide(risky, .allowOnce) } == "cancelled" && auth.asked == 1)
        #expect(await code { try await store.decide(risky, .allowAlways) } == "cancelled" && auth.asked == 2)
        #expect(await code { try await store.overrule(risky.id) } == "cancelled" && auth.asked == 3)
        #expect(await code { try await store.decide(risky, .deny) } == nil)
        #expect(await code { try await store.decide(risky, .denyAlways) } == nil)
        var calm = risky
        calm.risk = .medium
        #expect(await code { try await store.decide(calm, .allowOnce) } == nil)
        #expect(auth.asked == 3)
        // The device lost its code: nothing gets through, and the reason is said.
        auth.result = .unavailable
        #expect(await code { try await store.decide(risky, .allowOnce) } == "owner_not_confirmed")
        withExtendedLifetime(hub) {}
    }

    @Test func allowAllAsksOnce() async throws {
        let (app, hub, auth, risky) = make()
        try await app.store!.confirmOwner(for: [risky, risky])
        #expect(await code { try await app.store!.decide(risky, .allowOnce, confirmed: true) } == nil)
        #expect(auth.asked == 1)
        withExtendedLifetime(hub) {}
    }

    @Test func offByDefaultAndOffOnlyByTheOwner() async throws {
        #expect(!AppLockSettings().confirmsRisky)
        #expect(try !AcornJSON.decoder.decode(AppLockSettings.self, from: Data(#"{"isOn":true}"#.utf8)).confirmsRisky)
        let (app, hub, auth, risky) = make(on: false, .cancelled)
        try await app.store!.confirmOwner(for: [risky])
        #expect(auth.asked == 0)
        await #expect(throws: AppLock.ChangeError.notConfirmed) { try await hub.lock.setConfirmsRisky(true) }
        auth.result = .passed
        try await hub.lock.setConfirmsRisky(true)
        #expect(hub.lock.space.settings.lock.confirmsRisky && !hub.lock.settings.isOn)
        auth.result = .cancelled
        await #expect(throws: AppLock.ChangeError.notConfirmed) { try await hub.lock.setConfirmsRisky(false) }
        #expect(hub.lock.settings.confirmsRisky)
    }
}
