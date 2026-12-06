import { useEffect, useState } from 'react'
import { absoluteTime, relativeTime } from '../lib/utils'

interface RelativeTimeProps {
  iso: string
  className?: string
}

export function RelativeTime({ iso, className }: RelativeTimeProps) {
  const [, setTick] = useState(0)
  useEffect(() => {
    const timer = setInterval(() => setTick((t) => t + 1), 30_000)
    return () => clearInterval(timer)
  }, [])
  return (
    <time className={className} dateTime={iso} title={absoluteTime(iso)}>
      {relativeTime(iso)}
    </time>
  )
}
