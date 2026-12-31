/* Runs on the viewer's audio thread: hands the microphone's sound to shell.js
   in pieces of about 20 ms (see openMic there). */
class Mic extends AudioWorkletProcessor {
  constructor() { super(); this.buf = new Float32Array(1024); this.n = 0; }
  process(inputs) {
    const ch = inputs[0][0];
    if (ch) for (let i = 0; i < ch.length; i++) {
      this.buf[this.n++] = ch[i];
      if (this.n === this.buf.length) {
        this.port.postMessage(this.buf, [this.buf.buffer]);
        this.buf = new Float32Array(1024); this.n = 0;
      }
    }
    return true;
  }
}
registerProcessor('vitrine-mic', Mic);
