// Draws thousands of log characters in one WebGL call and moves each one between two places.

import { LETTER, buildProgram, fitCanvas, uploadLetters } from "./gl.js";

export const STRIDE = 15;
export const KIND = { file: 0, calf: 1, text: 2 };

const VERTEX = `#version 300 es
precision highp float;
layout(location=0) in vec2 corner;
layout(location=1) in vec4 place;   // from.xy, to.xy
layout(location=2) in vec4 look;    // tone from, tone to, glyph from, glyph to
layout(location=3) in vec4 drift;   // delay, angle, reach, row
layout(location=4) in vec3 end;     // size.xy, kind
uniform vec2 view, cell, focus, aim;
uniform float zoom, morph, time, scan, handoff;
uniform vec3 pointer;
uniform sampler2D atlas;
out vec2 uv;
out vec4 shade;
out float warmth;
flat out float glyph;

vec3 light(float tone) {
  return vec3(smoothstep(.46, .74, tone), mix(.2, 1., smoothstep(.02, .42, tone)), smoothstep(.54, .62, tone));
}
float hash(vec2 p) { return fract(sin(dot(p, vec2(127.1, 311.7))) * 43758.5453); }

void main() {
  const float SPREAD = .9;
  float t = clamp(morph * (1. + SPREAD) - drift.x * SPREAD, 0., 1.);
  t = t * t * (3. - 2. * t);

  vec2 from = aim + (place.xy - focus) * zoom;
  vec2 away = from + cell * zoom * .5 - pointer.xy;
  float push = pointer.z * exp(-dot(away, away) / 9000.) * (1. - t);
  from += normalize(away + .01) * push * (26. + 60. * hash(place.xy));

  vec2 size = mix(cell * zoom, end.xy, t);
  vec2 at = mix(from, place.zw, t);
  at += vec2(cos(drift.y), sin(drift.y)) * sin(t * 3.14159) * drift.z * view.y;

  float band = drift.w - scan;
  float tone = look.x + .4 * exp(-band * band / 5.) * (1. - t);
  vec3 a = light(tone);
  vec3 b = end.z > 1.5 ? vec3(0., 1., 0.) : light(look.y);
  float alpha = 1.;
  if (end.z < .5) alpha = 1. - smoothstep(.72, 1., t);
  if (end.z > 1.5) alpha = 1. - handoff * step(.5, t);
  shade = vec4(mix(a, b, t), alpha);
  warmth = mix(smoothstep(.25, .85, tone), end.z > 1.5 ? 1. : smoothstep(.25, .85, look.y), t);

  float flick = step(.9965, hash(place.xy + floor(time * 7.))) * (1. - step(.01, t));
  glyph = t > .5 ? look.w : mix(look.z, floor(hash(place.yx + time) * 95.), flick);
  uv = corner;
  vec2 p = (at + corner * size) / view * 2. - 1.;
  gl_Position = vec4(p.x, -p.y, 0., 1.);
}`;

const FRAGMENT = `#version 300 es
precision highp float;
in vec2 uv;
in vec4 shade;
in float warmth;
flat in float glyph;
uniform sampler2D atlas;
uniform vec3 ink, shadow;
out vec4 color;
${LETTER}
void main() {
  float g = letterAt(atlas, glyph, uv, dFdx(uv), dFdy(uv));
  float letter = g * shade.y + (1. - g) * shade.x * .5;
  float block = shade.x * (1. - g * .88);
  float a = mix(letter, block, shade.z) * shade.w;
  color = vec4(mix(shadow, ink, warmth) * a, a);
}`;

export class Mosaic {
  static create(canvas, font, colors) {
    const gl = canvas.getContext("webgl2", { alpha: true, antialias: false, premultipliedAlpha: true });
    return gl && new Mosaic(gl, font, colors);
  }

  constructor(gl, font, { ink, shadow }) {
    this.gl = gl;
    this.count = 0;
    this.uniforms = buildProgram(gl, VERTEX, FRAGMENT, [
      "view", "cell", "focus", "aim", "zoom", "morph", "time", "scan", "handoff", "pointer", "ink", "shadow",
    ]);
    gl.uniform3fv(this.uniforms.ink, ink);
    gl.uniform3fv(this.uniforms.shadow, shadow);

    gl.bindVertexArray(gl.createVertexArray());
    gl.bindBuffer(gl.ARRAY_BUFFER, gl.createBuffer());
    gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([0, 0, 1, 0, 0, 1, 1, 1]), gl.STATIC_DRAW);
    gl.enableVertexAttribArray(0);
    gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0);
    this.cells = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, this.cells);
    let offset = 0;
    [4, 4, 4, 3].forEach((size, i) => {
      gl.enableVertexAttribArray(i + 1);
      gl.vertexAttribPointer(i + 1, size, gl.FLOAT, false, STRIDE * 4, offset * 4);
      gl.vertexAttribDivisor(i + 1, 1);
      offset += size;
    });

    uploadLetters(gl, font);
    gl.enable(gl.BLEND);
    gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA);
  }

  resize(width, height) {
    this.view = [width, height];
    fitCanvas(this.gl, width, height);
  }

  setCells(data) {
    this.count = data.length / STRIDE;
    this.gl.bufferData(this.gl.ARRAY_BUFFER, data, this.gl.STATIC_DRAW);
  }

  draw({ cell, focus, aim, zoom, morph, time, scan, handoff, pointer }) {
    const { gl, uniforms: u } = this;
    gl.uniform2fv(u.view, this.view);
    gl.uniform2fv(u.cell, cell);
    gl.uniform2fv(u.focus, focus);
    gl.uniform2fv(u.aim, aim);
    gl.uniform1f(u.zoom, zoom);
    gl.uniform1f(u.morph, morph);
    gl.uniform1f(u.time, time);
    gl.uniform1f(u.scan, scan);
    gl.uniform1f(u.handoff, handoff);
    gl.uniform3fv(u.pointer, pointer);
    gl.clearColor(0, 0, 0, 0);
    gl.clear(gl.COLOR_BUFFER_BIT);
    gl.drawArraysInstanced(gl.TRIANGLE_STRIP, 0, 4, this.count);
  }
}
