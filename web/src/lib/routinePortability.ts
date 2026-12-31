const RE_LOCAL_HOME_PATH = /(?:^|[\s"'=:(,`])(?:~\/|\$HOME\/|\$\{HOME\}\/|\/Users\/[A-Za-z0-9._-]+\/|\/home\/[A-Za-z0-9._-]+\/|\/root\/|[A-Za-z]:[\\/]+Users[\\/]|%USERPROFILE%[\\/])/i;
const RE_SHELL_SSH = /(?:^|[;&|(\s"'`])(?:exec\s+|\/usr\/bin\/)?ssh\s+(?:-[A-Za-z0-9]|[^\s"'`;|&]+)/;
const RE_PROMPT_SSH = /(?:^|[`"'(&;|]|\bexec\s+)\s*ssh\s+(?:-[A-Za-z0-9]|[^\s`"']+@|[a-zA-Z0-9._-]+\s+[^\s`"']+)/;

export interface RoutinePortabilityCheckInput {
  watchCommand?: string;
  setupCommand?: string;
  prompt?: string;
  targetDevice?: string;
  failoverPolicy?: string;
}

export function isRoutineHardPinned(targetDevice?: string, failoverPolicy?: string): boolean {
  const td = (targetDevice || '').trim().replace(/^(?:host:|node:)/i, '').trim();
  if (!td || td.toLowerCase() === 'auto') return false;
  const fp = (failoverPolicy || '').trim().toLowerCase();
  return fp !== 'auto';
}

export function nextFailoverPolicyForTargetDevice(
  prevTarget: string,
  nextTarget: string,
  currentFailover: string
): 'auto' | 'primary_only' {
  const prev = prevTarget.trim();
  const next = nextTarget.trim();
  if (!next) return 'auto';
  if (!prev) return 'primary_only';
  return currentFailover === 'primary_only' ? 'primary_only' : 'auto';
}

export function hasRoutinePortabilityRisk(input: RoutinePortabilityCheckInput): boolean {
  if (isRoutineHardPinned(input.targetDevice, input.failoverPolicy)) {
    return false;
  }
  const watch = (input.watchCommand || '').trim();
  const setup = (input.setupCommand || '').trim();
  const prompt = (input.prompt || '').trim();
  if (watch && (RE_LOCAL_HOME_PATH.test(watch) || RE_SHELL_SSH.test(watch))) {
    return true;
  }
  if (setup && (RE_LOCAL_HOME_PATH.test(setup) || RE_SHELL_SSH.test(setup))) {
    return true;
  }
  if (prompt && (RE_LOCAL_HOME_PATH.test(prompt) || RE_PROMPT_SSH.test(prompt))) {
    return true;
  }
  return false;
}
