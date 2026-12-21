import AVFoundation
import UIKit
import Speech

/// The speech at both ends of a call with Mayka: what the user says, as
/// text, and her sentences, aloud. It knows nothing of the conversation; the
/// call itself (when to send, what to say, when to stop her) is decided in
/// the app (src/voice). This is the part to replace for another voice.
///
/// One audio session carries both ways in the system's voice-chat mode, so
/// the phone takes her voice out of what the microphone hears and she can be
/// talked over. Rust reaches the class by name (voice_ios.rs) and hears back
/// through `tell`: a kind and its text.
///
///   started            the call is listening
///   hearing <words>    what has been said so far, as it is said
///   heard   <words>    the user stopped talking: what they said
///   spoke              she has said all she was given
///   denied  <which>    the microphone or speech recognition is not allowed
///   failed  <why>      the call could not start, or cannot go on
///   ended   <why>      the call is over
@objc(CommitariumVoice)
final class CommitariumVoice: NSObject, AVSpeechSynthesizerDelegate, AVAudioPlayerDelegate {
    @objc static let shared = CommitariumVoice()

    private override init() {
        super.init()
        // The phone's own voice tells when a sentence is over, on a call
        // and when a reply is read aloud outside one.
        synthesizer.delegate = self
    }

    /// How long a silence ends what the user is saying. A silence is no
    /// sound of a voice and no new word: the words alone arrive in bursts,
    /// with gaps of their own in the middle of a sentence.
    private static let pause: TimeInterval = 1.3
    /// A shorter silence, which may or may not be the end: told as "lull",
    /// so the server can start on the remark's sound while the rest of the
    /// pause runs, and its wording is there sooner when the remark does end.
    private static let lull: TimeInterval = 0.5
    /// The words a lull was last told for, so each is told once.
    private var lullAt = ""
    /// With no new word for this long a remark is over whatever the sound,
    /// so a noisy room cannot hold it open.
    private static let longest: TimeInterval = 4
    /// The pause that ends a remark of a single word.
    private static let pauseAlone: TimeInterval = 2.4
    /// How long recognition may take to settle on a finished remark.
    private static let settle: TimeInterval = 1.2
    /// How loud the microphone is when someone speaks, of a full signal 1.
    private static let voiceLevel: Float = 0.02

    private var tell: ((NSString, NSString) -> Void)?
    private let engine = AVAudioEngine()
    private let synthesizer = AVSpeechSynthesizer()
    private let recognizer = SFSpeechRecognizer(locale: Locale(identifier: "en-US"))
    private var request: SFSpeechAudioBufferRecognitionRequest?
    /// The remark being listened to.
    private var remark: Remark?
    /// Remarks that are over and whose last wording is still awaited.
    private var settling: [Remark] = []
    /// The sound of what the user says, for the server's own recognition.
    private let recording = Recording()
    private var quiet: Timer?
    private var heard = ""
    /// When the last new word came, and when a voice last sounded.
    private var lastWord = Date.distantPast
    private var lastSound = Date.distantPast
    private var active = false
    /// A call is wanted: asked for and not hung up. Starting takes a while
    /// (the phone may ask for the microphone first), and a call hung up in
    /// the meantime must not begin.
    private var wanted = false
    /// A reply is being read aloud outside a call: her voice, and no
    /// microphone. How many of its sentences have been said goes with
    /// each "spoke".
    private var reading = false
    private var sentencesSaid = 0
    /// What she has yet to say, in order: words for the phone's own voice,
    /// or a recording of a sentence from the server's voice.
    private enum Line {
        case words(String)
        case sound(Data)
    }
    private var lines: [Line] = []
    private var saying = false
    private var player: AVAudioPlayer?
    /// Tells how loud her recorded voice is as it plays, for the call's
    /// picture.
    private var meter: Timer?
    /// Rounds in a row that ended in an error with nothing heard.
    private var misses = 0
    private var lastMiss = Date.distantPast

    private lazy var voice: AVSpeechSynthesisVoice? = {
        func rank(_ voice: AVSpeechSynthesisVoice) -> Int {
            var rank = voice.language == "en-US" ? 1 : 0
            if voice.quality == .enhanced { rank += 2 }
            if #available(iOS 16.0, *), voice.quality == .premium { rank += 4 }
            return rank
        }
        let english = AVSpeechSynthesisVoice.speechVoices().filter { $0.language.hasPrefix("en") }
        return english.max { rank($0) < rank($1) } ?? AVSpeechSynthesisVoice(language: "en-US")
    }()

    /// Her name is Spanish, short for María del Carmen: "Ma y Ka", said like
    /// "mica". A voice reading English says it wrong unless told.
    private static let name = "Mayka"
    private static let nameSaid = "ˈmaɪ.kɑ"

    private static func pronounced(_ text: String) -> NSAttributedString {
        let said = NSMutableAttributedString(string: text)
        let key = NSAttributedString.Key(AVSpeechSynthesisIPANotationAttribute)
        var from = text.startIndex
        while let found = text.range(of: name, options: .caseInsensitive, range: from..<text.endIndex) {
            said.addAttribute(key, value: nameSaid, range: NSRange(found, in: text))
            from = found.upperBound
        }
        return said
    }

    @objc func start(_ tell: @escaping @convention(block) (NSString, NSString) -> Void) {
        DispatchQueue.main.async {
            self.tell = tell
            self.wanted = true
            if self.reading {
                self.reading = false
                self.silence()
            }
            guard !self.active else {
                self.say("started")
                return
            }
            self.ask()
        }
    }

    @objc func stop() {
        DispatchQueue.main.async {
            self.wanted = false
            self.end("")
        }
    }

    /// Gets ready to read a reply aloud outside a call: the sentences then
    /// come through `speak` and `play`, as on a call.
    @objc func read(_ tell: @escaping @convention(block) (NSString, NSString) -> Void) {
        DispatchQueue.main.async {
            guard !self.active, !self.wanted else { return }
            self.tell = tell
            self.silence()
            self.sentencesSaid = 0
            if !self.reading {
                // Heard with the phone's ringer switched off, like a call.
                let session = AVAudioSession.sharedInstance()
                try? session.setCategory(.playback, mode: .spokenAudio)
                try? session.setActive(true)
                self.reading = true
            }
        }
    }

    @objc func readStop() {
        DispatchQueue.main.async {
            guard self.reading else { return }
            self.reading = false
            self.silence()
            if !self.active {
                try? AVAudioSession.sharedInstance().setActive(false, options: .notifyOthersOnDeactivation)
            }
        }
    }

    @objc func speak(_ text: NSString) {
        DispatchQueue.main.async {
            guard self.active || self.reading else { return }
            self.lines.append(.words(text as String))
            self.sayNext()
        }
    }

    /// Plays a sentence the server's voice recorded, after what is waiting.
    @objc func play(_ sound: NSData) {
        let sound = sound as Data
        DispatchQueue.main.async {
            guard self.active || self.reading else { return }
            self.lines.append(.sound(sound))
            self.sayNext()
        }
    }

    private func sayNext() {
        guard active || reading, !saying else { return }
        guard !lines.isEmpty else {
            say("spoke", String(sentencesSaid))
            return
        }
        saying = true
        switch lines.removeFirst() {
        case .words(let text):
            let utterance = AVSpeechUtterance(attributedString: Self.pronounced(text))
            utterance.voice = voice
            synthesizer.speak(utterance)
        case .sound(let sound):
            guard let player = try? AVAudioPlayer(data: sound) else {
                said()
                return
            }
            player.delegate = self
            player.isMeteringEnabled = true
            self.player = player
            if !player.play() {
                said()
                return
            }
            meter?.invalidate()
            meter = Timer.scheduledTimer(withTimeInterval: 0.05, repeats: true) { [weak self] _ in
                guard let self, let player = self.player else { return }
                player.updateMeters()
                // From quiet (-45 dB) to full, as 0 to 1.
                let level = max(0, min(1, (player.averagePower(forChannel: 0) + 45) / 35))
                self.say("level", String(format: "%.2f", level))
            }
        }
    }

    private func said() {
        guard saying else { return }
        saying = false
        sentencesSaid += 1
        player = nil
        meter?.invalidate()
        meter = nil
        sayNext()
    }

    /// Stops her mid-word and drops what she had yet to say.
    @objc func hush() {
        DispatchQueue.main.async { self.silence() }
    }

    private func silence() {
        lines.removeAll()
        saying = false
        player?.stop()
        player = nil
        meter?.invalidate()
        meter = nil
        synthesizer.stopSpeaking(at: .immediate)
    }

    private func say(_ kind: String, _ text: String = "") {
        tell?(kind as NSString, text as NSString)
    }

    private func ask() {
        SFSpeechRecognizer.requestAuthorization { status in
            guard status == .authorized else {
                DispatchQueue.main.async {
                    self.wanted = false
                    self.say("denied", "speech")
                }
                return
            }
            let answer: (Bool) -> Void = { allowed in
                DispatchQueue.main.async {
                    if allowed {
                        self.begin()
                    } else {
                        self.wanted = false
                        self.say("denied", "microphone")
                    }
                }
            }
            if #available(iOS 17.0, *) {
                AVAudioApplication.requestRecordPermission(completionHandler: answer)
            } else {
                AVAudioSession.sharedInstance().requestRecordPermission(answer)
            }
        }
    }

    private func begin() {
        guard wanted, !active else { return }
        guard let recognizer, recognizer.isAvailable else {
            say("failed", "Speech recognition is not available right now.")
            return
        }
        do {
            let session = AVAudioSession.sharedInstance()
            try session.setCategory(.playAndRecord, mode: .voiceChat, options: [.allowBluetooth, .defaultToSpeaker])
            try session.setActive(true)
            try engine.inputNode.setVoiceProcessingEnabled(true)
            try listenToTheMicrophone()
        } catch {
            say("failed", error.localizedDescription)
            quietDown()
            return
        }
        active = true
        misses = 0
        // The phone stays awake through a call, so it can lie on a table
        // with the call's screen showing.
        UIApplication.shared.isIdleTimerDisabled = true
        let center = NotificationCenter.default
        center.addObserver(self, selector: #selector(interrupted(_:)),
                           name: AVAudioSession.interruptionNotification, object: nil)
        center.addObserver(self, selector: #selector(rerouted(_:)),
                           name: .AVAudioEngineConfigurationChange, object: engine)
        listen()
        quiet = Timer.scheduledTimer(withTimeInterval: 0.1, repeats: true) { [weak self] _ in
            self?.checkForSilence()
        }
        say("started")
    }

    private func listenToTheMicrophone() throws {
        let input = engine.inputNode
        input.removeTap(onBus: 0)
        var told = Date.distantPast
        var toldLoud = Date.distantPast
        // How loud the room is with nobody talking: it follows the quietest
        // moments at once and creeps up otherwise, so a voice kept low in a
        // quiet room and a normal one in a loud room both stand out from it.
        var room: Float = Self.voiceLevel
        input.installTap(onBus: 0, bufferSize: 1024, format: input.outputFormat(forBus: 0)) { [weak self] buffer, _ in
            self?.request?.append(buffer)
            // A voice sounding keeps a remark open; told at most ten times
            // a second.
            guard let samples = buffer.floatChannelData?[0], buffer.frameLength > 0 else { return }
            self?.recording.add(samples, count: Int(buffer.frameLength), rate: buffer.format.sampleRate)
            var sum: Float = 0
            for index in 0..<Int(buffer.frameLength) { sum += samples[index] * samples[index] }
            let level = (sum / Float(buffer.frameLength)).squareRoot()
            let now = Date()
            room = min(max(level, 0.0005), room * 1.002)
            // How loud the user is over the room, 0 to 1, for the picture of
            // their voice; told twenty times a second.
            if now.timeIntervalSince(toldLoud) > 0.05 {
                toldLoud = now
                let loud = min(1, max(0, level - room) * 14)
                DispatchQueue.main.async { self?.say("loud", String(format: "%.2f", loud)) }
            }
            if level > max(room * 3, 0.003), now.timeIntervalSince(told) > 0.1 {
                told = now
                DispatchQueue.main.async { self?.lastSound = now }
            }
        }
        engine.prepare()
        try engine.start()
    }

    /// The microphone's sound as the server's recognition takes it: 16 kHz,
    /// one channel, 16-bit. It is written from the audio thread and read
    /// from others, so everything goes through its lock.
    private final class Recording {
        private let lock = NSLock()
        private var sound = Data()
        /// A remark is being said: before that only the last moments are
        /// kept, so its first word is not cut off.
        private var open = false
        private var finished: [Data] = []
        private static let rate = 16000.0
        private static let before = 2 * 16000 * 2
        private static let longest = 60 * 16000 * 2

        func add(_ samples: UnsafePointer<Float>, count: Int, rate: Double) {
            // Each sample out is the mean of the samples in its stretch.
            let step = max(rate / Self.rate, 1)
            var out = [Int16]()
            out.reserveCapacity(Int(Double(count) / step) + 1)
            var from = 0.0
            while Int(from) < count {
                let end = min(Int(from + step), count)
                var sum: Float = 0
                for index in Int(from)..<max(end, Int(from) + 1) { sum += samples[index] }
                let mean = sum / Float(max(end - Int(from), 1))
                out.append(Int16(max(-1, min(1, mean)) * 32767))
                from += step
            }
            lock.lock()
            defer { lock.unlock() }
            out.withUnsafeBufferPointer { sound.append(UnsafeBufferPointer(rebasing: $0[...])) }
            let most = open ? Self.longest : Self.before
            if sound.count > most { sound = sound.suffix(most) }
        }

        func begin() {
            lock.lock()
            open = true
            lock.unlock()
        }

        /// The remark is over: its sound waits to be taken.
        func close() {
            lock.lock()
            finished.append(sound)
            sound = Data()
            open = false
            lock.unlock()
        }

        /// The oldest finished remark, taken; or the one being said, so far.
        func take(finished done: Bool) -> Data {
            lock.lock()
            defer { lock.unlock() }
            if !done { return open ? sound : Data() }
            return finished.isEmpty ? Data() : finished.removeFirst()
        }

        func clear() {
            lock.lock()
            sound = Data()
            finished = []
            open = false
            lock.unlock()
        }
    }

    /// The sound of a remark for the server's recognition: the oldest
    /// finished one (once per "closed"), or the one being said so far.
    @objc func audio(_ finished: Bool) -> NSData {
        recording.take(finished: finished) as NSData
    }

    /// One thing the user says, as recognition follows it.
    private final class Remark {
        var text = ""
        /// Handed over, or given up: nothing more comes of it.
        var done = false
        var task: SFSpeechRecognitionTask?
        var request: SFSpeechAudioBufferRecognitionRequest?
    }

    /// Starts a round of listening: one thing the user says.
    private func listen() {
        guard let recognizer else { return }
        // A round begun anew (the microphone changed, recognition failed)
        // drops the one before; a finished one is closed by finish().
        if let open = remark, !open.done {
            open.done = true
            open.task?.cancel()
        }
        let request = SFSpeechAudioBufferRecognitionRequest()
        request.shouldReportPartialResults = true
        request.taskHint = .dictation
        // Her name is no English word; this lets it be heard as written.
        request.contextualStrings = [Self.name]
        if recognizer.supportsOnDeviceRecognition { request.requiresOnDeviceRecognition = true }
        if #available(iOS 16.0, *) { request.addsPunctuation = true }
        let mine = Remark()
        mine.request = request
        remark = mine
        self.request = request
        heard = ""
        mine.task = recognizer.recognitionTask(with: request) { [weak self] result, error in
            DispatchQueue.main.async {
                guard let self, self.active, !mine.done else { return }
                let current = mine === self.remark
                if let result {
                    let text = result.bestTranscription.formattedString
                    mine.text = text
                    if current {
                        self.misses = 0
                        if text != self.heard {
                            if self.heard.isEmpty { self.recording.begin() }
                            self.heard = text
                            self.lastWord = Date()
                            self.say("hearing", text)
                        }
                    }
                    if result.isFinal {
                        // The last word on what was said, often better than
                        // what it looked like on the way.
                        mine.done = true
                        if current {
                            // A round that ended with nothing heard is no
                            // remark: there is nothing to make out.
                            guard !text.isEmpty || !self.heard.isEmpty else {
                                self.listen()
                                return
                            }
                            self.closed()
                            self.listen()
                        }
                        self.handOver(text)
                    }
                } else if error != nil {
                    mine.done = true
                    if !current || !mine.text.isEmpty {
                        // Recognition gave up on it; what it had stands.
                        if current {
                            self.closed()
                            self.listen()
                        }
                        self.handOver(mine.text)
                        return
                    }
                    // Only errors on each other's heels mean recognition
                    // is gone; a long silence gives one now and then.
                    let now = Date()
                    self.misses = now.timeIntervalSince(self.lastMiss) < 3 ? self.misses + 1 : 1
                    self.lastMiss = now
                    if self.misses > 5 {
                        self.end("Speech recognition stopped.", failed: true)
                        return
                    }
                    DispatchQueue.main.asyncAfter(deadline: .now() + 0.5) {
                        if self.active, mine === self.remark { self.listen() }
                    }
                }
            }
        }
    }

    private func checkForSilence() {
        guard active, !heard.isEmpty else { return }
        let now = Date()
        let sinceWord = now.timeIntervalSince(lastWord)
        // A single word is more often the start of a sentence not yet made
        // out than a whole remark, so it is given longer.
        let alone = !heard.trimmingCharacters(in: .whitespaces).contains(" ")
        let pause = alone ? Self.pauseAlone : Self.pause
        let silence = min(sinceWord, now.timeIntervalSince(lastSound))
        if silence >= pause || sinceWord >= Self.longest {
            lullAt = ""
            finish()
        } else if silence >= Self.lull {
            if lullAt != heard {
                lullAt = heard
                say("lull")
            }
        } else if !lullAt.isEmpty {
            // A voice again after the lull, with or without a new word yet:
            // what was begun on at the lull is not the whole remark.
            lullAt = ""
            say("resumed")
        }
    }

    /// The user stopped talking. Their remark is closed, and recognition
    /// goes over the whole of it once more: what it settles on is handed
    /// over, which is often not what it showed while they spoke. Listening
    /// for the next remark starts at once, so nothing said meanwhile is lost.
    private func finish() {
        guard let closing = remark, !closing.done else { return }
        remark = nil
        closing.request?.endAudio()
        settling.removeAll { $0.done }
        settling.append(closing)
        closed()
        listen()
        DispatchQueue.main.asyncAfter(deadline: .now() + Self.settle) {
            guard self.active, !closing.done else { return }
            // It did not settle in time: what was shown stands.
            closing.done = true
            closing.task?.cancel()
            self.handOver(closing.text)
        }
    }

    /// A remark is over: its sound is ready for the server's recognition,
    /// which can start on it while the phone's settles. Each "closed" is
    /// followed by one "heard", empty if the phone made nothing of it.
    private func closed() {
        recording.close()
        say("closed")
    }

    private func handOver(_ said: String) {
        say("heard", said.trimmingCharacters(in: .whitespacesAndNewlines))
    }

    private func quietDown() {
        UIApplication.shared.isIdleTimerDisabled = false
        quiet?.invalidate()
        remark?.done = true
        remark?.task?.cancel()
        remark = nil
        // Nothing of this call is handed over to the next one.
        for late in settling {
            late.done = true
            late.task?.cancel()
        }
        settling.removeAll()
        recording.clear()
        request = nil
        engine.inputNode.removeTap(onBus: 0)
        engine.stop()
        silence()
        try? AVAudioSession.sharedInstance().setActive(false, options: .notifyOthersOnDeactivation)
    }

    private func end(_ why: String, failed: Bool = false) {
        guard active else { return }
        active = false
        // Over, whoever ended it: reading aloud may have the voice again.
        wanted = false
        NotificationCenter.default.removeObserver(self)
        quietDown()
        say(failed ? "failed" : "ended", why)
    }

    /// A phone call or another app took the audio: the call is over.
    @objc private func interrupted(_ notification: Notification) {
        guard let raw = notification.userInfo?[AVAudioSessionInterruptionTypeKey] as? UInt,
              AVAudioSession.InterruptionType(rawValue: raw) == .began else { return }
        DispatchQueue.main.async { self.end("interrupted") }
    }

    /// A headset or the car came or went: the microphone is another one now.
    @objc private func rerouted(_ notification: Notification) {
        DispatchQueue.main.async {
            guard self.active else { return }
            do {
                try self.listenToTheMicrophone()
                self.listen()
            } catch {
                self.end(error.localizedDescription, failed: true)
            }
        }
    }

    func speechSynthesizer(_ synthesizer: AVSpeechSynthesizer, didFinish utterance: AVSpeechUtterance) {
        DispatchQueue.main.async { self.said() }
    }

    func audioPlayerDecodeErrorDidOccur(_ player: AVAudioPlayer, error: Error?) {
        DispatchQueue.main.async {
            if player === self.player { self.said() }
        }
    }

    func audioPlayerDidFinishPlaying(_ player: AVAudioPlayer, successfully flag: Bool) {
        DispatchQueue.main.async {
            if player === self.player { self.said() }
        }
    }
}
