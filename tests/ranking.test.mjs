import test from 'node:test';
import assert from 'node:assert/strict';
import {sortRanks} from '../v2/ui/ranking.ts';
test('sorts counts and latest use without changing the source',()=>{
  const items=[{Skill:'A',Count:5,Last:'2026-01-01T00:00:00Z'},{Skill:'B',Count:1,Last:'2026-01-03T00:00:00Z'},{Skill:'C',Count:2,Last:'2026-01-02T00:00:00Z'}];
  assert.deepEqual(sortRanks(items,'count').map(x=>x.Skill),['A','C','B']);
  assert.deepEqual(sortRanks(items,'recent').map(x=>x.Skill),['B','C','A']);
  assert.deepEqual(items.map(x=>x.Skill),['A','B','C']);
});
