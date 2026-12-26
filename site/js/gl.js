// WebGL setup shared by the opening and the footer.
const FIRST = 32;
const COUNT = 95;
const GRID = [16, 6];
const GLYPH = [64, 104];
export const BASELINE = 0.76; // where letters stand in their cell, from the top

export const glyphIndex = (char) => {
  const code = char.charCodeAt(0) - FIRST;
  return code >= 0 && code < COUNT ? code : 0;
};

// A colour from the stylesheet, as WebGL wants it.
export function colorOf(element, name) {
  const hex = getComputedStyle(element).getPropertyValue(name).trim();
  return [1, 3, 5].map((at) => parseInt(hex.slice(at, at + 2), 16) / 255);
}

// How strongly a letter covers the point uv of its cell.
export const LETTER = `
float letterAt(sampler2D atlas, float glyph, vec2 uv, vec2 dx, vec2 dy) {
  vec2 grid = vec2(${GRID[0]}., ${GRID[1]}.);
  vec2 cell = vec2(mod(glyph, grid.x), floor(glyph / grid.x));
  return textureGrad(atlas, (cell + clamp(uv, .02, .98)) / grid, dx / grid, dy / grid).r;
}`;

export function buildProgram(gl, vertex, fragment, uniforms) {
  const program = gl.createProgram();
  for (const [type, source] of [[gl.VERTEX_SHADER, vertex], [gl.FRAGMENT_SHADER, fragment]]) {
    const shader = gl.createShader(type);
    gl.shaderSource(shader, source);
    gl.compileShader(shader);
    if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) throw new Error(gl.getShaderInfoLog(shader));
    gl.attachShader(program, shader);
  }
  gl.linkProgram(program);
  if (!gl.getProgramParameter(program, gl.LINK_STATUS)) throw new Error(gl.getProgramInfoLog(program) || "WebGL program did not link");
  gl.useProgram(program);
  return Object.fromEntries(uniforms.map((name) => [name, gl.getUniformLocation(program, name)]));
}

function drawAtlas(font) {
  const canvas = document.createElement("canvas");
  canvas.width = GRID[0] * GLYPH[0];
  canvas.height = GRID[1] * GLYPH[1];
  const ctx = canvas.getContext("2d");
  ctx.fillStyle = "#fff";
  ctx.font = `500 ${GLYPH[0] / 0.6}px ${font}`;
  ctx.textAlign = "center";
  ctx.textBaseline = "alphabetic";
  for (let i = 0; i < COUNT; i++) {
    const x = (i % GRID[0]) * GLYPH[0];
    const y = Math.floor(i / GRID[0]) * GLYPH[1];
    ctx.save();
    ctx.beginPath();
    ctx.rect(x + 1, y + 2, GLYPH[0] - 2, GLYPH[1] - 4);
    ctx.clip();
    ctx.fillText(String.fromCharCode(FIRST + i), x + GLYPH[0] / 2, y + BASELINE * GLYPH[1]);
    ctx.restore();
  }
  return canvas;
}

export function uploadLetters(gl, font) {
  gl.bindTexture(gl.TEXTURE_2D, gl.createTexture());
  gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, drawAtlas(font));
  gl.generateMipmap(gl.TEXTURE_2D);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR_MIPMAP_LINEAR);
}

export function fitCanvas(gl, width, height) {
  const ratio = Math.min(devicePixelRatio, 2);
  gl.canvas.width = Math.round(width * ratio);
  gl.canvas.height = Math.round(height * ratio);
  gl.viewport(0, 0, gl.canvas.width, gl.canvas.height);
}
