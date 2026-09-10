import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { useConfirm } from './useConfirm'
import { useToast } from './useToast'

export function useTeacherPurge() {
  const purgingTeacherId = ref<string | null>(null)
  const confirm = useConfirm()
  const toast = useToast()
  const { t } = useI18n()

  async function purgeTeacher(teacher: { id: string; is_active: boolean; student_count: number }, name: string): Promise<boolean> {
    if (teacher.is_active || purgingTeacherId.value) return false
    purgingTeacherId.value = teacher.id
    let count = teacher.student_count
    try {
      while (true) {
        if (!(await confirm.show(
          t(count ? 'teachers.purge.owns_students' : 'teachers.purge.confirm', { name, count }),
          t(count ? 'teachers.purge.continue' : 'teachers.purge.button'), t('btn.cancel'),
        ))) return false
        if (count && !(await confirm.show(
          t('teachers.purge.final', { name, count }),
          t('teachers.purge.cascade', { count }), t('btn.cancel'),
          { requiredText: name, inputLabel: t('teachers.purge.type_name', { name }) },
        ))) return false
        try {
          await api.delete(`/dev/teachers/${encodeURIComponent(teacher.id)}/purge`, {
            params: { cascade_students: count > 0 },
          })
          toast.add(t('teachers.purge.success'))
          return true
        } catch (error: any) {
          const detail = error.response?.data?.detail
          if (error.response?.status === 409 && detail?.code === 'teacher_owns_students') {
            // Refresh the destructive scope and obtain fresh consent; never auto-cascade.
            count = detail.student_count
            teacher.student_count = count
            continue
          }
          toast.add(t(detail?.code === 'ios_offboarding_required' ? 'teachers.purge.ios_offboarding' : 'app.request_failed'))
          return false
        }
      }
    } finally {
      purgingTeacherId.value = null
    }
  }
  return { purgingTeacherId, purgeTeacher }
}
