import { useEffect, useState, type FormEvent } from 'react'
import { useNavigate } from 'react-router-dom'
import { useLang } from '../i18n'
import { ICONS, Icon } from '../ui'

/**
 * Search box of the home and news pages. "Найти" (and Enter) searches the news on the
 * site, imported ones included; "Спросить ассистента" hands the text to the AI assistant.
 */
export default function SearchBar({ value = '', onFind }: { value?: string; onFind: (q: string) => void }) {
  const { t } = useLang()
  const navigate = useNavigate()
  const [query, setQuery] = useState(value)
  // A search changed from outside (back button, reset) replaces what was typed.
  useEffect(() => setQuery(value), [value])

  const q = query.trim()
  const find = (e: FormEvent) => {
    e.preventDefault()
    onFind(q)
  }
  const ask = () => navigate(q ? `/assistant?q=${encodeURIComponent(q)}` : '/assistant')

  return (
    <form className="searchbar" onSubmit={find} role="search">
      <Icon d={ICONS.search} size={22} />
      <input
        aria-label={t('home.searchLabel')}
        placeholder={t('home.search')}
        enterKeyHint="search"
        value={query}
        onChange={(e) => setQuery(e.target.value)}
      />
      <button className="btn dark" type="submit">{t('search.find')}</button>
      <button className="btn secondary" type="button" onClick={ask}>{t('search.ask')}</button>
    </form>
  )
}
