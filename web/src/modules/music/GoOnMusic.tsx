import { useQuery } from '@tanstack/react-query'
import Artwork from '../../components/Artwork'
import GoOn from '../../components/GoOn'
import { albumLink, coverUrl, musicApi } from './api'

// The albums you heard last, first on Browsy's first page.
export default function GoOnMusic() {
  const { data } = useQuery({ queryKey: ['music', 'home', 'recent'], queryFn: () => musicApi.albums('recent', 0, {}, 12) })
  return (data ?? []).slice(0, 2).map((a) => <GoOn key={a.id} to={albumLink(a.id)} picture={<Artwork src={coverUrl(a.coverArt, 256)} fly={`album:${a.id}`} className="h-14 w-14 rounded-mark" />} title={a.name} sub={a.artist ?? ''} />)
}
