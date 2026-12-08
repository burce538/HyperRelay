import { useOperations, useResource, numeric, string, type Context } from './PageParts'

export type FolderItem = { id: number; name: string }

export function useFolders(path: string, folder: string, setFolder: (value: string) => void, context: Context, enabled = true) {
  const resource = useResource<{ folders: FolderItem[] }>(enabled ? path : null, context)
  const operations = useOperations(context)
  const selected = resource.data?.folders?.find(value => String(value.id) === folder)
  const folders = resource.data?.folders ?? []
  function editor(edit: boolean) {
    operations.open({ title: edit ? '重命名文件夹' : '新建文件夹',
      initial: selected && edit ? selected : undefined, fields: [{ key: 'name', label: '文件夹名称', required: true }],
      run: async values => { await operations.mutate(path, 'PUT', { ...values, id: edit ? selected?.id : 0 }); resource.refresh() },
    })
  }
  function move(ids: number[], onSaved: () => void) {
    operations.open({ title: '移动到文件夹', fields: [{
      key: 'folder_id', label: '目标文件夹', type: 'number', required: true,
      options: [{ value: 0, label: '未分类' }, ...folders.map(value => ({ value: value.id, label: value.name }))],
    }], run: async data => {
      await operations.mutate(path + '/bind', 'POST', { folder_id: numeric(data.folder_id), item_ids: ids })
      resource.refresh()
      onSaved()
    } })
  }
  return {
    ...resource, folders, move, notices: operations.components,
    controls: <div className="page-actions">
      <button className="button compact" onClick={() => editor(false)}>新建文件夹</button>
      {selected && <><button className="button compact" onClick={() => editor(true)}>重命名</button>
        <button className="button compact danger" onClick={() => operations.open({
          title: '删除文件夹', description: `删除「${selected.name}」，其中的项目将归入未分类。`,
          run: async () => {
            await operations.mutate(path, 'DELETE', { ids: [selected.id] }); setFolder(''); resource.refresh()
          },
        })}>删除文件夹</button></>}
    </div>,
    selector: <select aria-label="按文件夹筛选" value={folder} onChange={event => setFolder(event.target.value)}>
      <option value="">全部文件夹</option><option value="unbound">未分类</option>
      {folders.map(item => <option key={item.id} value={item.id}>{string(item.name)}</option>)}
    </select>,
  }
}
