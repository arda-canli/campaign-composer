// three ships no types, and @types/three would add six dependencies for the few classes the
// scene uses. The module is typed `any` here and the scene narrows it to the ThreeLike interface
// it actually calls (scene.ts); the contract test builds the scene against the real module so a
// wrong name or argument shows up as a failing test, not as a blank canvas.
declare module 'three'
