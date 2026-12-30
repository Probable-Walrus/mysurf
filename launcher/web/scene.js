const MAP_POINTS = `#version 300 es
layout(location=0) in vec4 p; layout(location=1) in vec3 n; uniform mat4 m; uniform vec3 eye; uniform bool lines;
out vec3 w; out vec3 no; flat out float k;
void main(){ w=p.xyz; no=normalize(n); k=p.w; gl_Position=m*vec4(w,1.); if(lines){ if(dot(no,eye-w)<0.) gl_Position=vec4(2,2,2,1); else gl_Position.z-=.0006*gl_Position.w; } }`;
const MAP_COLORS = `#version 300 es
precision highp float; in vec3 w; in vec3 no; flat in float k; uniform vec3 at,bg,wall,ramp,ink; uniform float near; uniform bool lines; out vec4 o;
void main(){ float f=smoothstep(near*3.2,near*.5,distance(w,at)); bool s=k==1.;
 if(lines){ o=vec4(s?ramp:ink,(s?.95:.3)*mix(.12,1.,f)); return; }
 float l=.75+.25*dot(no,normalize(vec3(.3,.5,.8))); vec3 c=s?mix(wall,ramp,.42):wall; o=vec4(mix(bg,c*l,mix(.22,1.,f)),1.); }`;
// Each piece of a path is a flat strip with the same width on the screen everywhere, because WebGL only has thin lines.
const PATH_POINTS = `#version 300 es
layout(location=0) in vec3 a; layout(location=1) in vec3 b; uniform mat4 m; uniform vec2 size; uniform float px;
void main(){ vec4 A=m*vec4(a,1.),B=m*vec4(b,1.); float e=gl_VertexID>1?1.:0.,s=(gl_VertexID&1)==1?1.:-1.;
 if(A.w<1.||B.w<1.){ gl_Position=vec4(2,2,2,1); return; }
 vec2 d=normalize((B.xy/B.w-A.xy/A.w)*size+1e-5); vec4 q=mix(A,B,e); q.xy+=vec2(-d.y,d.x)*s*px/size*q.w; q.z-=.0012*q.w; gl_Position=q; }`;
const PATH_COLORS = `#version 300 es
precision highp float; uniform vec4 c; out vec4 o; void main(){ o=c; }`;

export function scene(canvas, { onDraw, onMove, onReset }) {
  const gl = canvas.getContext('webgl2', { alpha: false });
  if (!gl) return null;
  const cam = { at: [0, 0, 0], yaw: -2.2, pitch: 0.6, dist: 2600 };
  let world, path, mesh = null, parts = null, what = null, strips = new Map(), matrix = null, eye = [0, 0, 0], size = [1, 1], waiting = false;

  function program(points, colors) {
    const p = gl.createProgram(), at = {};
    for (const [type, source] of [[gl.VERTEX_SHADER, points], [gl.FRAGMENT_SHADER, colors]]) {
      const s = gl.createShader(type);
      gl.shaderSource(s, source); gl.compileShader(s); gl.attachShader(p, s);
      if (!gl.getShaderParameter(s, gl.COMPILE_STATUS) && !gl.isContextLost()) throw new Error(gl.getShaderInfoLog(s));
    }
    gl.linkProgram(p);
    for (let i = gl.getProgramParameter(p, gl.ACTIVE_UNIFORMS) - 1; i >= 0; i--) { const { name } = gl.getActiveUniform(p, i); at[name] = gl.getUniformLocation(p, name); }
    return { p, at };
  }
  function buffer(data, fields) {
    const vao = gl.createVertexArray(), b = gl.createBuffer();
    gl.bindVertexArray(vao); gl.bindBuffer(gl.ARRAY_BUFFER, b); gl.bufferData(gl.ARRAY_BUFFER, data, gl.STATIC_DRAW);
    fields();
    return { vao, b };
  }
  const drop = x => { gl.deleteVertexArray(x.vao); gl.deleteBuffer(x.b); };

  // What bsp.Pack makes: two counts, then 12 bytes for each corner of a triangle and each end of a line.
  function upload() {
    for (const x of parts || []) drop(x);
    parts = null;
    if (!mesh) return;
    const [corners, ends] = new Uint32Array(mesh, 0, 2);
    parts = [[8, corners], [8 + corners * 12, ends]].map(([from, n]) => ({ n, ...buffer(new Uint8Array(mesh, from, n * 12), () => {
      gl.enableVertexAttribArray(0); gl.vertexAttribPointer(0, 4, gl.SHORT, false, 12, 0);
      gl.enableVertexAttribArray(1); gl.vertexAttribPointer(1, 3, gl.BYTE, true, 12, 8);
    }) }));
  }
  function strip(d) {
    const out = [];
    for (let i = 5; i < d.length; i += 5) if (!d[i + 4]) out.push(d[i - 4], d[i - 3], d[i - 2] + 4, d[i + 1], d[i + 2], d[i + 3] + 4);
    return { n: out.length / 6, ...buffer(new Float32Array(out), () => {
      for (const i of [0, 1]) { gl.enableVertexAttribArray(i); gl.vertexAttribPointer(i, 3, gl.FLOAT, false, 24, i * 12); gl.vertexAttribDivisor(i, 1); }
    }) };
  }
  const start = () => { world = program(MAP_POINTS, MAP_COLORS); path = program(PATH_POINTS, PATH_COLORS); strips = new Map(); parts = null; upload(); };
  start();
  canvas.addEventListener('webglcontextlost', e => e.preventDefault());
  canvas.addEventListener('webglcontextrestored', () => { start(); draw(); });

  const back = () => { const c = Math.cos(cam.pitch); return [c * Math.cos(cam.yaw), c * Math.sin(cam.yaw), Math.sin(cam.pitch)]; };
  function aim() {
    const b = back(), r = [-Math.sin(cam.yaw), Math.cos(cam.yaw), 0], u = [b[1] * r[2] - b[2] * r[1], b[2] * r[0] - b[0] * r[2], b[0] * r[1] - b[1] * r[0]];
    eye = cam.at.map((v, i) => v + b[i] * cam.dist);
    const off = v => -(v[0] * eye[0] + v[1] * eye[1] + v[2] * eye[2]);
    const view = [r[0], u[0], b[0], 0, r[1], u[1], b[1], 0, r[2], u[2], b[2], 0, off(r), off(u), off(b), 1];
    const f = 1 / Math.tan(0.5), near = Math.max(8, cam.dist * 0.02), far = cam.dist + 40000;
    const lens = [f * size[1] / size[0], 0, 0, 0, 0, f, 0, 0, 0, 0, (far + near) / (near - far), -1, 0, 0, 2 * far * near / (near - far), 0];
    matrix = new Float32Array(16);
    for (let i = 0; i < 4; i++) for (let j = 0; j < 4; j++) for (let k = 0; k < 4; k++) matrix[i * 4 + j] += view[i * 4 + k] * lens[k * 4 + j];
    return { r, u };
  }
  function project(p) {
    const q = [0, 1, 2, 3].map(i => matrix[i] * p[0] + matrix[4 + i] * p[1] + matrix[8 + i] * p[2] + matrix[12 + i]);
    return q[3] < 1 ? null : [(q[0] / q[3] + 1) * size[0] / 2, (1 - q[1] / q[3]) * size[1] / 2];
  }
  function draw() {
    waiting = false;
    const sharp = Math.min(2, devicePixelRatio || 1), w = canvas.clientWidth, h = canvas.clientHeight;
    if (!what || !w || !h || gl.isContextLost()) return;
    if (canvas.width !== Math.round(w * sharp) || canvas.height !== Math.round(h * sharp)) { canvas.width = Math.round(w * sharp); canvas.height = Math.round(h * sharp); }
    size = [w, h]; aim();
    const { colors, paths } = what;
    gl.viewport(0, 0, canvas.width, canvas.height); gl.clearColor(...colors.bg, 1); gl.clear(gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT);
    gl.enable(gl.DEPTH_TEST); gl.enable(gl.BLEND); gl.blendFunc(gl.SRC_ALPHA, gl.ONE_MINUS_SRC_ALPHA);
    if (parts) {
      const u = world.at, [faces, edges] = parts;
      gl.enable(gl.CULL_FACE); gl.cullFace(gl.FRONT); // Source goes around a face the other way; so you see into rooms from outside
      gl.useProgram(world.p); gl.uniformMatrix4fv(u.m, false, matrix); gl.uniform3fv(u.eye, eye); gl.uniform3fv(u.at, cam.at); gl.uniform1f(u.near, Math.max(1800, cam.dist * 1.1));
      for (const k of ['bg', 'wall', 'ramp', 'ink']) gl.uniform3fv(u[k], colors[k]);
      gl.uniform1i(u.lines, 0); gl.bindVertexArray(faces.vao); gl.drawArrays(gl.TRIANGLES, 0, faces.n);
      gl.depthMask(false);
      gl.uniform1i(u.lines, 1); gl.bindVertexArray(edges.vao); gl.drawArrays(gl.LINES, 0, edges.n);
      gl.disable(gl.CULL_FACE);
    }
    gl.depthMask(false);
    gl.useProgram(path.p); gl.uniformMatrix4fv(path.at.m, false, matrix); gl.uniform2f(path.at.size, w, h);
    for (const { points, color, px } of paths) {
      if (!strips.has(points)) strips.set(points, strip(points));
      const s = strips.get(points);
      gl.bindVertexArray(s.vao);
      for (const behind of [true, false]) {
        gl.depthFunc(behind ? gl.GREATER : gl.LEQUAL); gl.uniform1f(path.at.px, behind ? 1.6 : px); gl.uniform4f(path.at.c, ...color, behind ? 0.22 : 1);
        gl.drawArraysInstanced(gl.TRIANGLE_STRIP, 0, 4, s.n);
      }
    }
    gl.depthFunc(gl.LEQUAL); gl.depthMask(true);
    onDraw(project);
  }
  const soon = () => { if (!waiting) { waiting = true; requestAnimationFrame(draw); } };

  let held = null;
  canvas.addEventListener('contextmenu', e => e.preventDefault());
  canvas.addEventListener('pointerdown', e => { held = { x: e.clientX, y: e.clientY, move: e.button !== 0 || e.shiftKey }; canvas.setPointerCapture(e.pointerId); });
  canvas.addEventListener('pointermove', e => {
    if (!held) return;
    const dx = e.clientX - held.x, dy = e.clientY - held.y;
    held.x = e.clientX; held.y = e.clientY;
    if (held.move) { const { r, u } = aim(), s = cam.dist / size[1] * 1.1; cam.at = cam.at.map((v, i) => v - r[i] * dx * s + u[i] * dy * s); onMove(); }
    else { cam.yaw -= dx * 0.006; cam.pitch = Math.max(-1.5, Math.min(1.55, cam.pitch + dy * 0.006)); }
    soon();
  });
  for (const t of ['pointerup', 'pointercancel']) canvas.addEventListener(t, () => { held = null; });
  canvas.addEventListener('wheel', e => { e.preventDefault(); cam.dist = Math.max(150, Math.min(30000, cam.dist * Math.exp(e.deltaY * 0.0012))); soon(); }, { passive: false });
  canvas.addEventListener('dblclick', () => onReset());

  // WASD flies where you look, faster when zoomed out, and three times as fast with Shift. By place on the keyboard, not by letter.
  const down = new Set();
  let last = 0, shift = false;
  function fly(now) {
    if (!down.size) return;
    const k = n => +down.has('Key' + n), b = back(), s = Math.max(500, Math.min(6000, cam.dist * 0.8)) * (shift ? 3 : 1) * Math.min(0.05, (now - last) / 1000);
    const ahead = (k('W') - k('S')) * s, side = (k('D') - k('A')) * s;
    last = now;
    cam.at = cam.at.map((v, i) => v - b[i] * ahead + [-Math.sin(cam.yaw), Math.cos(cam.yaw), 0][i] * side);
    if (ahead || side) onMove();
    soon(); requestAnimationFrame(fly);
  }
  addEventListener('keyup', e => { shift = e.shiftKey; down.delete(e.code); });
  addEventListener('blur', () => down.clear());
  new ResizeObserver(soon).observe(canvas);

  return {
    cam,
    load(data) { mesh = data; upload(); soon(); },
    show(next) {
      what = next;
      for (const [k, s] of strips) if (!next.paths.some(p => p.points === k)) { drop(s); strips.delete(k); }
      soon();
    },
    key(e) {
      shift = e.shiftKey;
      if (!/^Key[WASD]$/.test(e.code) || e.ctrlKey || e.altKey || e.metaKey) return false;
      if (!down.size) { last = performance.now(); requestAnimationFrame(fly); }
      down.add(e.code);
      return true;
    },
    rest: () => down.clear(),
  };
}
