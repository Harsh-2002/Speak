// The recorder creates a 16 kHz AudioContext for live previews. This node
// emits 100 ms of mono PCM16 LE at a time, and writes no sound to its output.
class SpeakLiveAudio extends AudioWorkletProcessor {
  constructor() {
    super();
    this.reset();
    this.active = false;
    this.port.onmessage = ({ data }) => {
      this.active = data === "active";
      this.reset();
    };
  }
  reset() {
    this.pcm = new DataView(new ArrayBuffer(3200));
    this.offset = 0;
  }
  process(inputs) {
    const samples = inputs[0]?.[0];
    if (!samples || !this.active) return true;
    for (const value of samples) {
      const sample = Math.min(1, Math.max(-1, value));
      this.pcm.setInt16(this.offset, sample * (sample < 0 ? 32768 : 32767), true);
      this.offset += 2;
      if (this.offset === this.pcm.byteLength) {
        const buffer = this.pcm.buffer;
        this.port.postMessage(buffer, [buffer]);
        this.reset();
      }
    }
    return true;
  }
}
registerProcessor("speak-live-audio", SpeakLiveAudio);
