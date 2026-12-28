# GTAOPass, from three.js r187

three.js 0.188 removed `GTAOPass` and its shaders
([#36077](https://github.com/mrdoob/three.js/pull/36077)). Its replacement, `GTAONode`, works only
with `WebGPURenderer`, and the Office draws with `WebGLRenderer`. These files are r187's own, so the
Office keeps its look: only the import paths were changed. They are under three.js's MIT
[`LICENSE`](LICENSE); the types are from `@types/three` 0.187 (MIT).

Delete this folder if the Office moves to `WebGPURenderer`: `GTAONode` is in three itself.
