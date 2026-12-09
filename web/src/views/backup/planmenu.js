// Kontextmenü eines Backup-Plans (Übersicht und Liste der Pläne): dieselben Aktionen wie die
// Detailleiste (PlanPanel). Die Seiten reichen ihre eigenen Abläufe herein.
import { runPlan, checkPlan, testRestorePlan, deletePlan, backupPath } from '../../lib/backup.js'
import { askConfirm } from '../../lib/ask.svelte.js'
import { navigate } from '../../lib/router.svelte.js'
import { t, errorText } from '../../lib/i18n.js'

// planMenuItems: o = { data, start(plan, fn) (startet einen Lauf und zeigt ihn), edit(plan),
// deleted(plan), error(text) }.
export function planMenuItems(plan, o) {
  const canRun = !plan.running && !!o.data?.borgFound
  const repos = o.data?.repositories || []
  const mine = plan.mode === 'single' ? repos.filter((r) => r.id === plan.repositoryId) : repos.filter((r) => r.planId === plan.id)
  const items = [
    { icon: 'play', label: t('backup.runNow'), disabled: !canRun, action: () => o.start(plan, runPlan) },
    { icon: 'edit', label: t('backup.edit'), action: () => o.edit(plan) },
    { divider: true },
    { icon: 'check', label: t('backup.check.now'), disabled: !canRun, action: () => o.start(plan, checkPlan) },
    { icon: 'search', label: t('backup.testRestore.now'), disabled: !canRun, action: () => o.start(plan, testRestorePlan) },
  ]
  if (mine.length === 1) {
    items.push({ icon: 'archive', label: t('backup.nav.archives'), action: () => navigate(backupPath('archives', 'repo=' + mine[0].id)) })
  }
  items.push({ divider: true })
  items.push({
    icon: 'trash',
    label: t('backup.delete'),
    danger: true,
    action: async () => {
      if (!(await askConfirm(t('backup.plan.deleteConfirm', { name: plan.name }), { danger: true }))) return
      try {
        await deletePlan(plan.id)
        o.deleted(plan)
      } catch (err) {
        o.error(errorText(err))
      }
    },
  })
  return items
}
