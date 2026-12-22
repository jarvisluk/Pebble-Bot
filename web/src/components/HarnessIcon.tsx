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

type IconEntry = { kind: 'img'; src: string } | { kind: 'svg'; raw: string };

const svgDataUri = (raw: string): string => `data:image/svg+xml;charset=utf-8,${encodeURIComponent(raw)}`;

const ICON_MAP: Record<string, IconEntry> = {
  opencode: { kind: 'svg', raw: opencodeSvg },
  codebuddy: { kind: 'img', src: svgDataUri(codebuddySvg) },
  qoder: { kind: 'svg', raw: qoderSvg },
  codex: { kind: 'img', src: svgDataUri(codexSvg) },
  claude: { kind: 'img', src: svgDataUri(claudeSvg) },
  grok: { kind: 'svg', raw: grokSvg },
  trae: { kind: 'img', src: svgDataUri(traeSvg) },
  pi: { kind: 'svg', raw: piSvg },
  dsh: { kind: 'img', src: svgDataUri(dshSvg) },
  agy: { kind: 'img', src: svgDataUri(agySvg) },
};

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
        <img src={entry.src} alt="" width={20} height={20} className="harness-icon-img" />
      )}
    </span>
  );
};
