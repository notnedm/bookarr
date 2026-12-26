import { PlayIcon } from '@heroicons/react/24/outline'
import { api } from '../../../api/client'
import { useJobs } from '../../../api/hooks'
import { Loadable } from '../../../components/admin/Loadable'
import { useAction } from '../../../components/admin/useAction'
import { Button } from '../../../components/ui/Button'
import { formatDuration, formatRelativeTime } from '../../../components/ui/format'
import { Table, TBody, Td, Th, THead, Tr } from '../../../components/ui/Table'

const time = (iso: string | null) => (iso ? <time title={new Date(iso).toLocaleString()}>{formatRelativeTime(iso)}</time> : '—')

export function JobsPage() {
  const { data, error } = useJobs()
  const { busy, run } = useAction()
  return (
    <section className="py-6">
      <h2 className="mb-4 text-xl font-bold text-white">Jobs</h2>
      <Loadable data={data} error={error}>
        {(jobs) => (
          <Table>
            <THead>
              <Tr>
                <Th>Name</Th>
                <Th>Interval</Th>
                <Th>Last run</Th>
                <Th>Next run</Th>
                <Th>Duration</Th>
                <Th>Last error</Th>
                <Th />
              </Tr>
            </THead>
            <TBody>
              {jobs.map((job) => (
                <Tr key={job.name}>
                  <Td className="font-medium whitespace-nowrap text-white">{job.displayName}</Td>
                  <Td>{formatDuration(job.intervalSeconds)}</Td>
                  <Td className="whitespace-nowrap">{time(job.lastRun)}</Td>
                  <Td className="whitespace-nowrap">{time(job.nextRun)}</Td>
                  <Td>{job.lastRun ? (job.lastDurationMs < 1000 ? `${job.lastDurationMs}ms` : formatDuration(job.lastDurationMs / 1000)) : '—'}</Td>
                  <Td className="max-w-64 truncate text-red-300">
                    <span title={job.lastError}>{job.lastError}</span>
                  </Td>
                  <Td>
                    <Button
                      variant="secondary"
                      size="sm"
                      loading={job.running || busy === job.name}
                      disabled={!!busy}
                      onClick={() => void run(job.name, () => api.post(`settings/jobs/${encodeURIComponent(job.name)}/run`), `${job.displayName} started`)}
                    >
                      <PlayIcon />
                      Run now
                    </Button>
                  </Td>
                </Tr>
              ))}
            </TBody>
          </Table>
        )}
      </Loadable>
    </section>
  )
}
