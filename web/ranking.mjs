export function sortRanks(ranks, order) {
  return [...ranks].sort((a,b)=>{
    const primary = order === 'recent' ? Date.parse(b.Last)-Date.parse(a.Last) : b.Count-a.Count;
    return primary || a.Skill.localeCompare(b.Skill);
  });
}
