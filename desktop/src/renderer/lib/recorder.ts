// Records the microphone for dictation: raw samples, which speech.ts turns
// into the 16 kHz WAV the daemon transcribes. A ScriptProcessorNode rather
// than an AudioWorklet: it needs no module URL, which the app's and the
// phone page's Content-Security-Policy would each have to allow.
import { downsample, joinChunks, level, SPEECH_RATE } from './speech.ts';

export type MicError = 'refused' | 'missing' | 'failed';

// micError says why getUserMedia failed, as the composer words it.
export function micError(err: unknown): MicError {
  const name = (err as { name?: string })?.name ?? '';
  if (name === 'NotAllowedError' || name === 'SecurityError') return 'refused';
  if (name === 'NotFoundError' || name === 'OverconstrainedError' || name === 'NotReadableError') return 'missing';
  return 'failed';
}

// canRecord is whether this page may ask for the microphone at all.
export function canRecord(): boolean {
  return typeof navigator !== 'undefined' && !!navigator.mediaDevices?.getUserMedia && typeof AudioContext !== 'undefined';
}

export class Recorder {
  private chunks: Float32Array[] = [];
  private done = false;

  private constructor(
    private readonly stream: MediaStream,
    private readonly ctx: AudioContext,
    private readonly node: ScriptProcessorNode,
  ) {}

  // start asks for the microphone and records until stop or cancel;
  // onLevel hears its loudness, 0 to 1, a few times a second.
  static async start(onLevel?: (level: number) => void): Promise<Recorder> {
    const stream = await navigator.mediaDevices.getUserMedia({ audio: { echoCancellation: true, noiseSuppression: true, channelCount: 1 } });
    const ctx = new AudioContext();
    const source = ctx.createMediaStreamSource(stream);
    const node = ctx.createScriptProcessor(4096, 1, 1);
    const r = new Recorder(stream, ctx, node);
    node.onaudioprocess = (e) => {
      if (r.done) return;
      const data = new Float32Array(e.inputBuffer.getChannelData(0));
      r.chunks.push(data);
      onLevel?.(level(data));
    };
    source.connect(node);
    // A processor only runs connected to the output; it writes silence there.
    node.connect(ctx.destination);
    return r;
  }

  // stop ends the recording and gives it at the daemon's rate.
  stop(): Float32Array {
    const samples = joinChunks(this.chunks);
    const rate = this.ctx.sampleRate;
    this.cancel();
    return downsample(samples, rate, SPEECH_RATE);
  }

  // cancel ends it and drops what it heard.
  cancel(): void {
    if (this.done) return;
    this.done = true;
    this.node.disconnect();
    for (const track of this.stream.getTracks()) track.stop();
    void this.ctx.close().catch(() => {});
    this.chunks = [];
  }
}
