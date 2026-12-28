import Foundation

extension OffsiteStatus {
    var placePatch: OffsitePatch {
        var p = OffsitePatch()
        (p.kind, p.folder) = (kind, folder)
        (p.host, p.port, p.user, p.signIn) = (host, port, user, signIn)
        (p.endpoint, p.region, p.bucket, p.accessKey) = (endpoint, region, bucket, accessKey)
        return p
    }

    func keepsLogin(with p: OffsitePatch) -> Bool {
        (p.kind ?? kind) == kind && (p.host ?? host) == host && (p.port ?? port) == port && (p.user ?? user) == user
            && (p.accessKey ?? accessKey) == accessKey && Self.address(p.endpoint ?? endpoint) == endpoint
    }

    func losesLogin(with p: OffsitePatch) -> Bool {
        isSetUp && hasLogin && needsLogin && !keepsLogin(with: p)
    }

    var needsLogin: Bool { kind == .s3 || signIn == .password }

    private static func address(_ typed: String) -> String {
        var a = Substring(typed)
        while a.hasSuffix("/") { a.removeLast() }
        return a.isEmpty || a.contains("://") ? String(a) : "https://" + a
    }

    var keyPatch: OffsitePatch {
        var p = OffsitePatch(on: kind == .sftp ? nil : false)
        p.kind = .sftp
        p.signIn = .key
        return p
    }
}

extension AcornStore {
    func moveOffsite(from old: OffsiteStatus, to place: OffsitePatch, password: String?) async throws {
        var isStored = false
        do {
            setBackups(try await api.saveOffsite(place))
            isStored = true
            setBackups(try await api.testOffsite())
            var on = OffsitePatch(on: true)
            on.password = password
            setBackups(try await api.saveOffsite(on))
        } catch {
            guard old.isSetUp else { throw error }
            throw await goBack(to: old, after: error, hasNewLogin: isStored && place.login != nil && old.keepsLogin(with: place))
        }
    }

    func makeOffsiteKey(from old: OffsiteStatus, form: OffsitePatch) async throws {
        guard old.isSetUp else { return setBackups(try await api.saveOffsite(form)) }
        do { setBackups(try await api.saveOffsite(old.keyPatch)) } catch { throw await goBack(to: old, after: error) }
        if let note = await putBack(old) { throw AcornError(code: "offsite_off", message: note) }
    }

    private func goBack(to old: OffsiteStatus, after error: any Error, hasNewLogin: Bool = false) async -> AcornError {
        var failure = AcornError.from(error)
        let note = await putBack(old)
            ?? (hasNewLogin && old.needsLogin ? String(localized: "Only the new credentials for \(old.place) are saved. If they’re wrong, enter the right ones.") : nil)
        failure.hint = [failure.hint, note].compactMap(\.self).joined(separator: " ").nonEmpty
        return failure
    }

    private func putBack(_ old: OffsiteStatus) async -> String? {
        do {
            try await refreshBackups()
            if let now = backups?.offsite, now.placePatch != old.placePatch || now.on != old.on {
                var back = old.placePatch
                back.on = old.on && !old.losesLogin(with: now.placePatch)
                setBackups(try await api.saveOffsite(back))
            }
            guard let now = backups?.offsite, now.needsLogin, !now.hasLogin else { return nil }
            return String(localized: "Offsite backups to \(old.place) are paused until you re-enter its credentials.")
        } catch {
            return String(localized: "Couldn’t revert to \(old.place). Check your offsite backup settings.")
        }
    }
}
