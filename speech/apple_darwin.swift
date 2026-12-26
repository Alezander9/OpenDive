// Apple SpeechAnalyzer behind C functions for speech_darwin.go. The mic tap
// hands 16 kHz Int16 mono audio to Go (odAudio). Go's VAD feeds the speech
// back (od_speech_feed) and calls od_speech_finalize at the end of speech.
// Each utterance gets its own analyzer: finishing its input is what makes the
// analyzer finalize at once. Its words so far go to Go as they come (odWords).
import AVFoundation
import Speech

final class Utterance: @unchecked Sendable {
    let module: DictationTranscriber
    let analyzer: SpeechAnalyzer
    let input: AsyncStream<AnalyzerInput>.Continuation
    let started: Task<Void, Error>
    let text: Task<String, Error>

    init(locale: Locale, format: AVAudioFormat, words: [String]) {
        module = DictationTranscriber(locale: locale, contentHints: [], transcriptionOptions: [], reportingOptions: [.volatileResults, .frequentFinalization], attributeOptions: [])
        analyzer = SpeechAnalyzer(modules: [module])
        let (stream, cont) = AsyncStream<AnalyzerInput>.makeStream()
        input = cont
        let (module, analyzer) = (module, analyzer)
        text = Task {
            var finals = "", volatile = ""
            for try await r in module.results {
                if r.isFinal { finals += String(r.text.characters); volatile = "" } else { volatile = String(r.text.characters) }
                (finals + volatile).withCString { odWords($0) }
            }
            return finals + volatile
        }
        started = Task {
            if !words.isEmpty {
                let c = AnalysisContext()
                c.contextualStrings[.general] = words
                try await analyzer.setContext(c)
            }
            try await analyzer.prepareToAnalyze(in: format)
            try await analyzer.start(inputSequence: stream)
        }
    }

    func finish() async -> String {
        input.finish()
        do {
            try await started.value
            try await analyzer.finalizeAndFinishThroughEndOfInput()
            return try await text.value
        } catch {
            warn(error)
            return ""
        }
    }
}

final class Recognizer: @unchecked Sendable {
    var engine = AVAudioEngine()
    var mic = "" // its name, "" is the system's
    var watch: [NSObjectProtocol] = []
    var locale: Locale!
    var format: AVAudioFormat!
    var words: [String] = [] // contextual strings: names and words to expect
    let lock = NSLock()
    var now: Utterance?

    func start() async throws {
        guard await AVCaptureDevice.requestAccess(for: .audio) else { throw Fail("no microphone access, turn OpenDive on in System Settings > Privacy & Security > Microphone") }
        guard let l = await DictationTranscriber.supportedLocale(equivalentTo: .current) else { throw Fail("no dictation for \(Locale.current.identifier)") }
        let module = DictationTranscriber(locale: l, contentHints: [], transcriptionOptions: [], reportingOptions: [], attributeOptions: [])
        if let req = try await AssetInventory.assetInstallationRequest(supporting: [module]) { try await req.downloadAndInstall() }
        guard let f = await SpeechAnalyzer.bestAvailableAudioFormat(compatibleWith: [module]),
              f.commonFormat == .pcmFormatInt16, f.sampleRate == 16000, f.channelCount == 1 else { throw Fail("analyzer wants another audio format") }
        locale = l
        format = f

        engine = AVAudioEngine() // a new one follows the system's choice of microphone
        if let d = mics().first(where: { $0.name == mic }) { try use(d.uniqueID) }
        let mic = engine.inputNode.outputFormat(forBus: 0)
        guard let conv = AVAudioConverter(from: mic, to: f) else { throw Fail("no converter from \(mic)") }
        engine.inputNode.installTap(onBus: 0, bufferSize: 1024, format: mic) { buf, _ in
            let out = AVAudioPCMBuffer(pcmFormat: f, frameCapacity: AVAudioFrameCount(Double(buf.frameLength) * 16000 / mic.sampleRate) + 16)!
            var given = false
            conv.convert(to: out, error: nil) { _, status in
                if given { status.pointee = .noDataNow; return nil }
                given = true
                status.pointee = .haveData
                return buf
            }
            odAudio(out.int16ChannelData![0], Int32(out.frameLength))
        }
        try engine.start()
        // The engine stops when the system's microphone changes; the one the user chose can come and go.
        watch = [.AVAudioEngineConfigurationChange, AVCaptureDevice.wasDisconnectedNotification, AVCaptureDevice.wasConnectedNotification].map {
            NotificationCenter.default.addObserver(forName: $0, object: nil, queue: nil) { [engine, name = self.mic] n in
                if let d = n.object as? AVCaptureDevice { if d.name == name { odChanged() } } else if !engine.isRunning { odChanged() }
            }
        }
    }

    // use makes the engine record from the audio device uid.
    func use(_ uid: String) throws {
        var at = AudioObjectPropertyAddress(mSelector: kAudioHardwarePropertyTranslateUIDToDevice, mScope: kAudioObjectPropertyScopeGlobal, mElement: kAudioObjectPropertyElementMain)
        var name = uid as CFString, id = AudioDeviceID(0), size = UInt32(MemoryLayout<AudioDeviceID>.size)
        var e = withUnsafePointer(to: &name) { AudioObjectGetPropertyData(AudioObjectID(kAudioObjectSystemObject), &at, UInt32(MemoryLayout<CFString>.size), $0, &size, &id) }
        if e == noErr { e = AudioUnitSetProperty(engine.inputNode.audioUnit!, kAudioOutputUnitProperty_CurrentDevice, kAudioUnitScope_Global, 0, &id, size) }
        if e != noErr { throw Fail("cannot use the microphone \(mic) (\(e))") }
    }

    func stop() {
        watch.forEach(NotificationCenter.default.removeObserver)
        engine.stop()
        engine.inputNode.removeTap(onBus: 0)
        lock.withLock {
            now?.input.finish()
            now = nil
        }
    }

    // feed gives audio to the utterance, and starts one if there is none.
    func feed(_ b: AVAudioPCMBuffer) {
        lock.withLock {
            if now == nil { now = Utterance(locale: locale, format: format, words: words) }
            now!.input.yield(AnalyzerInput(buffer: b))
        }
    }

    // finalize ends the utterance and returns its words.
    func finalize() async -> String {
        guard let u = lock.withLock({ defer { now = nil }; return now }) else { return "" }
        return await u.finish()
    }
}

extension AVCaptureDevice {
    var name: String { localizedName.trimmingCharacters(in: .whitespaces) } // as the config gives it back
}

func mics() -> [AVCaptureDevice] {
    AVCaptureDevice.DiscoverySession(deviceTypes: [.microphone], mediaType: .audio, position: .unspecified).devices.filter { !$0.localizedName.hasPrefix("CADefaultDeviceAggregate") } // the engine's own
}

func warn(_ e: Error) { FileHandle.standardError.write("opendive: speech: \(e)\n".data(using: .utf8)!) }

struct Fail: Error, CustomStringConvertible {
    let description: String
    init(_ s: String) { description = s }
}

let rec = Recognizer()

// wait runs f on the Swift concurrency pool and blocks the calling thread until it ends.
func wait<T>(_ f: @escaping @Sendable () async -> T) -> T {
    var v: T?
    let done = DispatchSemaphore(value: 0)
    Task { v = await f(); done.signal() }
    done.wait()
    return v!
}

@_cdecl("od_speech_mics")
public func odSpeechMics() -> UnsafeMutablePointer<CChar> { strdup(mics().map(\.name).joined(separator: "\n")) }

@_cdecl("od_speech_start")
public func odSpeechStart(_ m: UnsafePointer<CChar>, _ w: UnsafePointer<CChar>) -> UnsafeMutablePointer<CChar>? {
    rec.mic = String(cString: m)
    rec.words = String(cString: w).split(separator: "\n").map(String.init)
    return wait { () -> String? in
        do { try await rec.start(); return nil } catch { return "\(error)" }
    }.map { strdup($0) }
}

@_cdecl("od_speech_stop")
public func odSpeechStop() { rec.stop() }

@_cdecl("od_speech_feed")
public func odSpeechFeed(_ p: UnsafePointer<Int16>, _ n: Int32) {
    let b = AVAudioPCMBuffer(pcmFormat: rec.format, frameCapacity: AVAudioFrameCount(n))!
    b.frameLength = AVAudioFrameCount(n)
    b.int16ChannelData![0].update(from: p, count: Int(n))
    rec.feed(b)
}

@_cdecl("od_speech_finalize")
public func odSpeechFinalize() -> UnsafeMutablePointer<CChar> {
    strdup(wait { await rec.finalize() })
}
