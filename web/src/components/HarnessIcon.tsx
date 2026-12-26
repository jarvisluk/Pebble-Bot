import React from 'react';
import opencodeSvg from '../assets/harnesses/opencode.svg?raw';
import codebuddySvg from '../assets/harnesses/codebuddy.svg?raw';
import qoderSvg from '../assets/harnesses/qoder.svg?raw';
import codexSvg from '../assets/harnesses/codex.svg?raw';
import claudeSvg from '../assets/harnesses/claude.svg?raw';
import grokSvg from '../assets/harnesses/grok.svg?raw';
import traeSvg from '../assets/harnesses/trae.svg?raw';
import piSvg from '../assets/harnesses/pi.svg?raw';
import dshSvg from '../assets/harnesses/dsh.svg?raw';
import agySvg from '../assets/harnesses/agy.svg?raw';

type IconEntry = { kind: 'img'; raw: string } | { kind: 'svg'; raw: string };

const ICON_MAP: Record<string, IconEntry> = {
  opencode: { kind: 'svg', raw: opencodeSvg },
  codebuddy: { kind: 'img', raw: codebuddySvg },
  qoder: { kind: 'svg', raw: qoderSvg },
  codex: { kind: 'img', raw: codexSvg },
  claude: { kind: 'img', raw: claudeSvg },
  grok: { kind: 'svg', raw: grokSvg },
  trae: { kind: 'img', raw: traeSvg },
  pi: { kind: 'svg', raw: piSvg },
  dsh: { kind: 'img', raw: dshSvg },
  agy: { kind: 'img', raw: agySvg },
};

const DATA_URI_CACHE = new Map<string, string>();

function getSvgDataUri(id: string, raw: string): string {
  const cached = DATA_URI_CACHE.get(id);
  if (cached !== undefined) return cached;
  const uri = `data:image/svg+xml;charset=utf-8,${encodeURIComponent(raw)}`;
  DATA_URI_CACHE.set(id, uri);
  return uri;
}

interface HarnessIconProps {
  id: string;
}

export const HarnessIcon: React.FC<HarnessIconProps> = ({ id }) => {
  const entry = ICON_MAP[id];
  return (
    <span className="harness-icon" aria-hidden="true">
      {!entry ? (
        <span className="harness-icon-fallback">{id.slice(0, 1).toUpperCase()}</span>
      ) : entry.kind === 'svg' ? (
        <span className="harness-icon-svg" dangerouslySetInnerHTML={{ __html: entry.raw }} />
      ) : (
        <img src={getSvgDataUri(id, entry.raw)} alt="" width={20} height={20} className="harness-icon-img" />
      )}
    </span>
  );
};
