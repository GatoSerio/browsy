import { useEffect } from 'react'
import { useQuery } from '@tanstack/react-query'
import { api } from '../../api'
import { start } from './device'

// The films kept on this device go on coming, on any page.
export default function Always() {
  const me = useQuery({ queryKey: ['me'], queryFn: api.me }).data?.id
  useEffect(() => void (me !== undefined && start(me).catch(() => {})), [me])
  return null
}
