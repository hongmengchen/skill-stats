import type { Ranking } from '../api/client.ts'
export function sortRanks<T extends Pick<Ranking, 'Skill' | 'Count' | 'Last'>>(ranks: T[], order: string) {
  return [...ranks].sort((a, b) => {
    const primary = order === 'recent' ? Date.parse(b.Last) - Date.parse(a.Last) : b.Count - a.Count
    return primary || a.Skill.localeCompare(b.Skill)
  })
}
