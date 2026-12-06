import { describe, expect, it } from 'vitest';
import { VITA_ANCHORS_YAML, VITA_IR_YAML, VITA_PATCHES_YAML } from '../data/personaPresets';
import {
  findYamlKeyOffset,
  parseAnchorsYaml,
  parsePatchesYaml,
  replaceBannedSlopBlock,
  serializeAnchorsYaml,
  serializePatchesYaml,
  upsertBlockScalar,
  upsertTopLevelScalar,
} from './personaYamlEdit';
import { parseYamlDoc } from './yamlLite';

describe('personaYamlEdit', () => {
  it('updates identity fields and banned slop without dropping other IR sections', () => {
    let next = upsertTopLevelScalar(VITA_IR_YAML, 'description', '新的描述');
    next = upsertBlockScalar(next, 'identity', 'display_name', '小维');
    next = replaceBannedSlopBlock(next, ['空话一'], ['delve']);

    const doc = parseYamlDoc(next);
    expect(doc.description).toBe('新的描述');
    expect((doc.identity as Record<string, unknown>).display_name).toBe('小维');
    expect((doc.identity as Record<string, unknown>).playful_short_name).toBe('小薇');
    expect(doc.core_psychology).toBeTruthy();
    expect(doc.lifestyle_tastes_desensitized).toBeTruthy();
    expect(((doc.voice_dna as Record<string, unknown>).banned_slop_lexicon as Record<string, unknown>).zh).toEqual([
      '空话一',
    ]);
  });

  it('locates IR section keys accurately', () => {
    const off = findYamlKeyOffset(VITA_IR_YAML, 'voice_dna');
    expect(off).not.toBeNull();
    expect(VITA_IR_YAML.slice(off!.start, off!.end)).toContain('voice_dna:');
  });

  it('round-trips anchors and patches preserving extra fields', () => {
    const anchorsForm = parseAnchorsYaml(VITA_ANCHORS_YAML);
    expect(anchorsForm.anchors.length).toBeGreaterThan(0);
    const anchorsYaml = serializeAnchorsYaml(anchorsForm);
    expect(parseAnchorsYaml(anchorsYaml).anchors[0].id).toBe(anchorsForm.anchors[0].id);

    const patchesForm = parsePatchesYaml(VITA_PATCHES_YAML);
    expect(patchesForm.patches.length).toBe(5);
    const patchesYaml = serializePatchesYaml(patchesForm);
    expect(parsePatchesYaml(patchesYaml).patches.map((p) => p.model_family)).toEqual(
      patchesForm.patches.map((p) => p.model_family)
    );
  });
});
