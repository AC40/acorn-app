import Foundation

extension OffsiteStatus {
    var placePatch: OffsitePatch {
        var p = OffsitePatch()
        p.folder = folder
        (p.host, p.port, p.user, p.signIn) = (host, port, user, signIn)
        return p
    }

    func keepsLogin(with p: OffsitePatch) -> Bool {
        (p.host ?? host) == host && (p.port ?? port) == port && (p.user ?? user) == user
    }

    func losesLogin(with p: OffsitePatch) -> Bool {
        isSetUp && hasLogin && needsLogin && !keepsLogin(with: p)
    }

    var needsLogin: Bool { signIn == .password }

    var keyPatch: OffsitePatch {
        var p = OffsitePatch()
        p.signIn = .key
        return p
    }
}

extension AcornStore {
    func moveOffsite(from old: OffsiteStatus, to place: OffsitePatch, password: String?) async throws {
        var changes = place
        changes.on = true
        changes.password = password
        do { try await showUnlessCancelled { try await api.testOffsite(changes) } } catch {
            guard Task.isCancelled else { throw error }
            throw await goBack(to: old, after: error)
        }
    }

    func moveOffsiteOnOlderServer(from old: OffsiteStatus, to place: OffsitePatch, password: String?) async throws {
        var isStored = false
        do {
            try await showUnlessCancelled { try await api.saveOffsite(place) }
            isStored = true
            try await showUnlessCancelled { try await api.testOffsite() }
            var on = OffsitePatch(on: true)
            on.password = password
            try await showUnlessCancelled { try await api.saveOffsite(on) }
        } catch {
            guard old.isSetUp || Task.isCancelled else { throw error }
            throw await goBack(to: old, after: error, hasNewLogin: isStored && place.login != nil && old.keepsLogin(with: place))
        }
    }

    func makeOffsiteKey(from old: OffsiteStatus, form: OffsitePatch) async throws {
        guard old.isSetUp else { return try await showUnlessCancelled { try await api.saveOffsite(form) } }
        do { try await showUnlessCancelled { try await api.saveOffsite(old.keyPatch) } } catch { throw await goBack(to: old, after: error) }
        guard let note = await putBack(old) else { return }
        let failure = AcornError(code: "offsite_off", message: note)
        if Task.isCancelled { report(failure) }
        throw failure
    }

    private func showUnlessCancelled(_ step: () async throws -> BackupOverview) async throws {
        try Task.checkCancellation()
        let overview = try await step()
        try Task.checkCancellation()
        setBackups(overview)
    }

    private func goBack(to old: OffsiteStatus, after error: any Error, hasNewLogin: Bool = false) async -> AcornError {
        var failure = AcornError.from(error)
        let note = await putBack(old)
            ?? (hasNewLogin && old.needsLogin ? String(localized: "Only the new credentials for \(old.place) are saved. If they’re wrong, enter the right ones.") : nil)
        if Task.isCancelled {
            if let note, old.isSetUp { report(AcornError(code: "offsite_off", message: note)) }
            return AcornError.from(CancellationError())
        }
        failure.hint = [failure.hint, note].compactMap(\.self).joined(separator: " ").nonEmpty
        return failure
    }

    private func putBack(_ old: OffsiteStatus) async -> String? {
        await Task { await putBackEvenAfterCancel(old) }.value
    }

    private func putBackEvenAfterCancel(_ old: OffsiteStatus) async -> String? {
        do {
            var overview = try await api.backups()
            if let now = overview.offsite, now.placePatch != old.placePatch || now.on != old.on {
                var back = old.placePatch
                back.on = old.on && !old.losesLogin(with: now.placePatch)
                overview = try await api.saveOffsite(back)
            }
            setBackups(overview)
            guard let now = overview.offsite, now.needsLogin, !now.hasLogin else { return nil }
            return String(localized: "Offsite backups to \(old.place) are paused until you re-enter its credentials.")
        } catch {
            return String(localized: "Couldn’t revert to \(old.place). Check your offsite backup settings.")
        }
    }
}
