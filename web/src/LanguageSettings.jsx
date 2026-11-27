import { useState } from 'react'
import SettingsFold from './SettingsFold.jsx'
import SettingsSelect from './SettingsSelect.jsx'
import { LOCALES } from './i18n/locale.js'
import { useLocale } from './i18n/useLocale.js'

/** 设置 · 语言：简体中文 / English */
export default function LanguageSettings() {
  const { locale, setLocale, t } = useLocale()
  const [open, setOpen] = useState(true)

  return (
    <SettingsFold
      title={t('settings.language')}
      desc={t('settings.languageDesc')}
      open={open}
      onToggle={() => setOpen((v) => !v)}
    >
      <div className="ma-capsule-row">
        <div className="ma-capsule-text">
          <span className="ma-capsule-label">{t('settings.languageLabel')}</span>
        </div>
        <SettingsSelect
          value={locale}
          ariaLabel={t('settings.languageLabel')}
          options={LOCALES.map((item) => ({ value: item.id, label: item.label }))}
          onChange={setLocale}
        />
      </div>
    </SettingsFold>
  )
}
