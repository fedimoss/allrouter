import { expect, test } from 'bun:test';
import { MODEL_FETCHABLE_CHANNEL_TYPES } from './channel.constants';

test('upstream model discovery includes VolcEngine and existing channel types', () => {
  expect(MODEL_FETCHABLE_CHANNEL_TYPES).toEqual(
    new Set([
      1, 4, 14, 34, 17, 26, 27, 24, 47, 25, 20, 23, 31, 40, 42, 48, 43, 45,
    ]),
  );
});
