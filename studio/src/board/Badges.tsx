import { harnessKey, type HarnessKey } from "./finish";
import pi from "./badges/pi.svg";
import omp from "./badges/omp.svg";
import claude from "./badges/claude.svg";
import codex from "./badges/codex.png";
import muse from "./badges/muse.svg";
import droid from "./badges/droid.svg";
import opencode from "./badges/opencode.svg";
import crush from "./badges/crush.png";
import agy from "./badges/agy.svg";
import grok from "./badges/grok.png";
import shell from "./badges/shell.svg";
import unknown from "./badges/unknown.svg";

// Vendors' own marks: owners and licences in badges/NOTICE.md.
const BADGES: Record<HarnessKey, string> = { pi, omp, claude, codex, muse, droid, opencode, crush, agy, grok, shell, unknown };

export const badgeOf = (harness?: string) => BADGES[harnessKey(harness)];

/** The harness's own mark. Decorative: the engraved name and the description already say the harness. */
export function Badge({ harness }: { harness?: string }) {
	return <img className="badge" src={badgeOf(harness)} alt="" aria-hidden="true" draggable={false} />;
}
