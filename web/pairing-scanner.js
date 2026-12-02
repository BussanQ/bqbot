// Camera frames are decoded on the phone. Stop every track on success, cancel or backgrounding.
export async function scanPairingCode(video, signal) {
  if (!navigator.mediaDevices?.getUserMedia) throw Error("相机不可用。也可以复制电脑上的配对信息，在「手动连接」中粘贴。");
  await import("./vendor/jsQR.js");
  if (signal.aborted) return null;
  let stream;
  try {
    stream = await navigator.mediaDevices.getUserMedia({ audio: false, video: { facingMode: { ideal: "environment" } } });
  } catch (error) {
    if (error.name === "NotAllowedError") throw Error("请在系统设置中允许 bqbot 使用相机，或手动粘贴配对信息。");
    throw Error("未能打开相机。可以在「手动连接」中粘贴电脑上的配对信息。");
  }
  const stop = () => {
    for (const track of stream.getTracks()) track.stop();
    video.srcObject = null;
  };
  signal.addEventListener("abort", stop, { once: true });
  try {
    if (signal.aborted) return null;
    video.srcObject = stream;
    await video.play();
    const canvas = document.createElement("canvas");
    const context = canvas.getContext("2d", { willReadFrequently: true });
    while (!signal.aborted) {
      if (video.readyState >= HTMLMediaElement.HAVE_CURRENT_DATA && video.videoWidth && video.videoHeight) {
        const scale = Math.min(1, 800 / Math.max(video.videoWidth, video.videoHeight));
        const width = Math.round(video.videoWidth * scale), height = Math.round(video.videoHeight * scale);
        if (canvas.width !== width || canvas.height !== height) {
          canvas.width = width;
          canvas.height = height;
        }
        context.drawImage(video, 0, 0, width, height);
        const pixels = context.getImageData(0, 0, width, height);
        const qr = globalThis.jsQR(pixels.data, width, height, { inversionAttempts: "dontInvert" });
        if (qr) return qr.data;
      }
      await new Promise(resolve => setTimeout(resolve, 120));
    }
    return null;
  } finally {
    signal.removeEventListener("abort", stop);
    stop();
  }
}
