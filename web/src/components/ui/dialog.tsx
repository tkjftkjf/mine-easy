import * as Dialog from '@radix-ui/react-dialog'

export { Dialog }

export function DialogContent({ children }: { children: React.ReactNode }) {
  return <Dialog.Portal>
    <Dialog.Overlay className="dialog-overlay" />
    <Dialog.Content className="dialog-content">{children}</Dialog.Content>
  </Dialog.Portal>
}
