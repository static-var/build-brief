// Gradle output from the recorded Android build. Every picture on the page is drawn with it.
export const LOG = `Configuration on demand is an incubating feature.
Reusing configuration cache.
> Task :domain:androidPreBuild UP-TO-DATE
> Task :core:androidPreBuild UP-TO-DATE
> Task :designsystem:androidPreBuild UP-TO-DATE
> Task :feature-events:androidPreBuild UP-TO-DATE
> Task :feature-rankings:androidPreBuild UP-TO-DATE
> Task :androidApp:preBuild UP-TO-DATE
> Task :feature-events:preAndroidMainBuild UP-TO-DATE
> Task :feature-matches:androidPreBuild UP-TO-DATE
> Task :feature-player:androidPreBuild UP-TO-DATE
> Task :androidApp:preDebugBuild UP-TO-DATE
> Task :data:androidPreBuild UP-TO-DATE
> Task :feature-about:androidPreBuild UP-TO-DATE
> Task :core:preAndroidMainBuild UP-TO-DATE
> Task :domain:preAndroidMainBuild UP-TO-DATE
> Task :data:preAndroidMainBuild UP-TO-DATE
> Task :designsystem:preAndroidMainBuild UP-TO-DATE
> Task :feature-news:androidPreBuild UP-TO-DATE
> Task :androidApp:mergeProjectDexDebug FROM-CACHE
> Task :androidApp:mergeExtDexDebug FROM-CACHE
> Task :androidApp:mergeDebugJavaResource
> Task :androidApp:packageDebug
> Task :androidApp:assembleDebug
> Task :androidApp:createDebugApkListingFileRedirect`.split("\n");

// Text for one row of a picture: a log line, then the next ones until the row is full.
export function rowText(row, length) {
  let text = "";
  for (let i = row; text.length < length; i++) text += LOG[i % LOG.length] + " ";
  return text;
}

export function loadImage(src) {
  const image = new Image();
  image.src = new URL(src, import.meta.url);
  return image.decode().then(() => image);
}

// Reads a grey picture with transparency as a grid of tones. Cells outside the subject are -1.
export function readTones(image, cols, rows, crop = [0, 0, image.width, image.height]) {
  const canvas = document.createElement("canvas");
  canvas.width = cols;
  canvas.height = rows;
  const ctx = canvas.getContext("2d", { willReadFrequently: true });
  ctx.imageSmoothingQuality = "high";
  ctx.drawImage(image, ...crop, 0, 0, cols, rows);
  const { data } = ctx.getImageData(0, 0, cols, rows);
  return Float32Array.from({ length: cols * rows }, (_, i) =>
    data[i * 4 + 3] < 118 ? -1 : data[i * 4] / 255
  );
}
