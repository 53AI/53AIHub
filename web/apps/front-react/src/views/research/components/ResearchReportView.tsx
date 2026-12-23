import { MdRenderer } from '@km/hub-ui-x-react'
import { Alert, Button, Empty, Spin } from 'antd'
import type { ResearchReportDetail } from '@/api/modules/research'
import { t } from '@/locales'

type ResearchReportViewProps = {
  detail?: ResearchReportDetail
  failureMessage?: string
  loading?: boolean
  onRetry?: () => void
  emptyMessage?: string
}

export const ResearchReportView = ({
  detail,
  failureMessage,
  loading = false,
  onRetry,
  emptyMessage
}: ResearchReportViewProps) => {
  if (loading)
    return (
      <div className="flex min-h-64 items-center justify-center">
        <Spin size="large" />
      </div>
    )
  if (failureMessage) {
    return (
      <Alert
        type="error"
        showIcon
        message={t('research.run_status_failed')}
        description={failureMessage}
        action={
          onRetry ? (
            <Button size="small" onClick={onRetry}>
              {t('research.retry')}
            </Button>
          ) : undefined
        }
      />
    )
  }
  if (!detail)
    return <Empty className="mt-10" description={emptyMessage || t('research.report_empty')} />

  const events = detail.events || []
  const facts = events.filter(
    (event) => !/infer|推断|推論/i.test(`${event.fact_status} ${event.change_type}`)
  )
  const inferences = events.filter((event) =>
    /infer|推断|推論/i.test(`${event.fact_status} ${event.change_type}`)
  )
  const evidences = detail.evidence || []
  const summary = detail.report?.executive_summary || ''
  const markdown = detail.report?.report_markdown || ''
  const section = (heading: RegExp): string => {
    const match = markdown.match(
      new RegExp(
        `(?:^|\\n)#{1,3}[^\\n]*${heading.source}[^\\n]*\\n([\\s\\S]*?)(?=\\n#{1,3} |$)`,
        'i'
      )
    )
    return match?.[1]?.trim() || ''
  }
  const conclusion = summary || section(/结论|摘要|conclusion|summary/)
  const markdownFacts = section(/已证实事实|事实|verified facts/)
  const markdownInference = section(/推断|inference/)
  const actions =
    detail.notification_recommendation?.reason || section(/建议动作|建议|actions|recommendations/)
  const safeMarkdown = (value: string): boolean => {
    const trimmed = value.trim()
    return (
      Boolean(trimmed) &&
      !trimmed.startsWith('{') &&
      !trimmed.startsWith('[') &&
      !/web_fetch|extractMode|billed_type|token|request.?id/i.test(trimmed)
    )
  }

  if (!(conclusion || facts.length || inferences.length || actions || safeMarkdown(markdown))) {
    return <Empty className="mt-10" description={t('research.report_empty')} />
  }

  return (
    <div className="space-y-6">
      {conclusion ? (
        <section>
          <h4 className="mb-3 text-sm font-medium text-primary">
            {t('research.report_conclusion')}
          </h4>
          <div className="text-sm leading-6 text-primary">
            <MdRenderer content={conclusion} />
          </div>
        </section>
      ) : null}
      {facts.length ? (
        <section>
          <h4 className="mb-3 text-sm font-medium text-primary">{t('research.report_facts')}</h4>
          <ul className="space-y-3">
            {facts.map((event) => (
              <li key={event.event_key} className="rounded-lg border border-[#E6E6E6] p-4">
                <div className="text-sm leading-6 text-primary">
                  <MdRenderer content={event.fact_summary || event.title} />
                </div>
                <div className="mt-3 flex flex-wrap gap-2">
                  {evidences
                    .filter(
                      (evidence) =>
                        event.source_ids.includes(evidence.source_id) &&
                        /^https?:\/\//i.test(evidence.url)
                    )
                    .map((evidence) => (
                      <a
                        key={evidence.evidence_id}
                        href={evidence.url}
                        target="_blank"
                        rel="noreferrer"
                        className="flex h-[22px] items-center gap-1 rounded-md bg-[#F4F4F7] px-2 text-[13px] text-[#6B7280] transition-all duration-300 hover:bg-[#EBF1FF] hover:text-[#2563EB]"
                      >
                        {evidence.title || t('research.report_source')}
                      </a>
                    ))}
                </div>
              </li>
            ))}
          </ul>
        </section>
      ) : safeMarkdown(markdownFacts) ? (
        <section>
          <h4 className="mb-3 text-sm font-medium text-primary">{t('research.report_facts')}</h4>
          <div className="text-sm leading-6 text-primary">
            <MdRenderer content={markdownFacts} />
          </div>
        </section>
      ) : null}
      {inferences.length ? (
        <section className="border-l-2 border-[#2563EB] pl-4">
          <span className="inline-flex h-5 items-center rounded-sm bg-[#EBF1FF] px-2 text-[13px] text-[#2563EB]">
            {t('research.report_inference')}
          </span>
          <ul className="mt-2 space-y-2">
            {inferences.map((event) => (
              <li key={event.event_key} className="text-sm leading-6 text-primary">
                <MdRenderer content={event.fact_summary || event.title} />
              </li>
            ))}
          </ul>
        </section>
      ) : safeMarkdown(markdownInference) ? (
        <section className="border-l-2 border-[#2563EB] pl-4">
          <span className="inline-flex h-5 items-center rounded-sm bg-[#EBF1FF] px-2 text-[13px] text-[#2563EB]">
            {t('research.report_inference')}
          </span>
          <div className="mt-2 text-sm leading-6 text-primary">
            <MdRenderer content={markdownInference} />
          </div>
        </section>
      ) : null}
      {actions ? (
        <section>
          <h4 className="mb-3 text-sm font-medium text-primary">{t('research.report_actions')}</h4>
          <div className="rounded-lg border border-[#E6E6E6] bg-[#FAFBFC] p-4 text-sm leading-6 text-primary">
            <MdRenderer content={actions} />
          </div>
        </section>
      ) : null}
      {!facts.length &&
      !inferences.length &&
      !actions &&
      safeMarkdown(markdown) &&
      markdown !== conclusion ? (
        <div className="text-sm leading-6 text-primary">
          <MdRenderer content={markdown} />
        </div>
      ) : null}
    </div>
  )
}
