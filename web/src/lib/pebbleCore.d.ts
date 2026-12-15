export interface PebbleGaze {
  k: number;
  gx: number;
  gy: number;
  eye?: number;
}

export interface PebbleParams {
  n: number;
  outline: Array<[number, number]>;
  corner: number;
  tilt: number;
  side: number;
  breath: number;
  blinkEvery: number;
  blinkOff: number;
  lookEvery: number;
  lookOff: number;
  lookSeed: number;
  bob: number;
}

export interface PebbleEyeRect {
  x: number;
  y: number;
  width: number;
  height: number;
  rx: number;
  cx: number;
  cy: number;
  lean: number;
}

export type PebbleCorner = [number, number, number, number, number, number];

export interface PebbleFrameData {
  corners: PebbleCorner[];
  pathD: string;
  bodyRotDeg: number;
  eyes: [PebbleEyeRect, PebbleEyeRect];
}

export declare const PEBBLE_LEGACY_SEEDS: Record<string, string>;
export declare const PEBBLE_SHAPE: {
  radius: Record<number, number>;
  radialJitter: number;
  angleJitter: number;
  maxAspect: number;
  area: number;
  curveSteps: number;
};
export declare function normalizePebbleAvatar(avatar?: string): string;
export declare function resolvePebbleSeed(id: string, avatar?: string): string;
export declare function randomPebbleAvatar(random?: () => number): string;
export declare function pebbleHash(s: string): number;
export declare function pebbleRandom(seed: number): () => number;
export declare function pebbleParams(id: string): PebbleParams;
export type PebbleMood = '' | 'think' | 'read' | 'write' | 'run' | 'reply' | 'wait';
export declare const PEBBLE_MOODS: Exclude<PebbleMood, ''>[];
export declare function pebbleMoodFor(tool?: string, interimKind?: string, waiting?: boolean): Exclude<PebbleMood, ''>;
export declare function pebbleFrame(
  P: PebbleParams,
  t: number,
  busy: boolean,
  g?: PebbleGaze,
  subBot?: boolean,
  mood?: PebbleMood
): PebbleFrameData;
export declare function pebblePath(corners: PebbleCorner[]): string;
