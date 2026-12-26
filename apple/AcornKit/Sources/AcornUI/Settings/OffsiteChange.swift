import Foundation

// The server can only test a place that it has stored. So a new place takes
// the seat of the one that works before anybody knows whether it works too.
// When it does not, the old one has to go back.

extension OffsiteStatus {
    /// The place alone, as a change that brings it back.
    var placePatch: OffsitePatch {
        var p = OffsitePatch()
        (p.kind, p.folder) = (kind, folder)
        (p.host, p.port, p.user, p.signIn) = (host, port, user, signIn)
        (p.endpoint, p.region, p.bucket, p.accessKey) = (endpoint, region, bucket, accessKey)
        return p
    }

    /// The server keeps a saved sign-in only with the place it was typed in for.
    func keepsLogin(with p: OffsitePatch) -> Bool {
        (p.kind ?? kind) == kind && (p.host ?? host) == host && (p.port ?? port) == port && (p.user ?? user) == user
            && (p.accessKey ?? accessKey) == accessKey && Self.address(p.endpoint ?? endpoint) == endpoint
    }

    /// The change costs the sign-in of a place that is in use: the server never
    /// gives it out, so the user must type it in again to go back.
    func losesLogin(with p: OffsitePatch) -> Bool {
        isSetUp && hasLogin && needsLogin && !keepsLogin(with: p)
    }

    /// The other way in is a key, and that one stays on the server.
    var needsLogin: Bool { kind == .s3 || signIn == .password }

    /// As the server writes the address of a storage.
    private static func address(_ typed: String) -> String {
        var a = Substring(typed)
        while a.hasSuffix("/") { a.removeLast() }
        return a.isEmpty || a.contains("://") ? String(a) : "https://" + a
    }

    /// What makes a key on the server. It works without a place, and a
    /// place over SFTP stays as it is.
    var keyPatch: OffsitePatch {
        var p = OffsitePatch(on: kind == .sftp ? nil : false)
        p.kind = .sftp
        p.signIn = .key
        return p
    }
}

extension AcornStore {
    /// Stores the place, tries it and turns the copies on. `password` locks
    /// the copies from now on; nil keeps the one there is.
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

    /// Makes the key of this server for SFTP. A place that is in use stays;
    /// else the form is stored, so that it is still there when the user comes
    /// back from the other server.
    func makeOffsiteKey(from old: OffsiteStatus, form: OffsitePatch) async throws {
        guard old.isSetUp else { return setBackups(try await api.saveOffsite(form)) }
        do { setBackups(try await api.saveOffsite(old.keyPatch)) } catch { throw await goBack(to: old, after: error) }
        if let note = await putBack(old) { throw AcornError(code: "offsite_off", message: note) }
    }

    /// Brings the old place back. The error also says what the user has to do for it.
    private func goBack(to old: OffsiteStatus, after error: any Error, hasNewLogin: Bool = false) async -> AcornError {
        var failure = AcornError.from(error)
        let note = await putBack(old)
            ?? (hasNewLogin && old.needsLogin ? String(localized: "The server has only the new sign-in for \(old.place). If it is wrong, enter the right one.") : nil)
        failure.hint = [failure.hint, note].compactMap(\.self).joined(separator: " ").nonEmpty
        return failure
    }

    /// Brings the old place back, and says what is missing there.
    private func putBack(_ old: OffsiteStatus) async -> String? {
        do {
            // The server may have refused the change, or its answer got lost.
            try await refreshBackups()
            if let now = backups?.offsite, now.placePatch != old.placePatch || now.on != old.on {
                var back = old.placePatch
                back.on = old.on && !old.losesLogin(with: now.placePatch)
                setBackups(try await api.saveOffsite(back))
            }
            guard let now = backups?.offsite, now.needsLogin, !now.hasLogin else { return nil }
            return String(localized: "The copies to \(old.place) are off until you enter its sign-in again.")
        } catch {
            return String(localized: "Acorn could not go back to \(old.place). Look at the place of the copies again.")
        }
    }
}
