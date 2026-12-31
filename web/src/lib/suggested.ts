import { useQuery } from '@tanstack/react-query'
import { api } from '../api'

// What AI agents suggested. The event stream says when there is more
// (lib/activity).
export function useSuggested() {
  const suggested = useQuery({ queryKey: ['suggestions'], queryFn: api.suggestions, staleTime: Infinity }).data ?? []
  return { suggested, waiting: suggested.reduce((n, s) => n + s.waiting, 0) }
}
