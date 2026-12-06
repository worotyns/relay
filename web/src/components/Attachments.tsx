import { useState } from 'react'
import { Download, File as FileIcon, X } from 'lucide-react'
import { apiUrl } from '../lib/api'
import type { Attachment } from '../lib/types'
import { formatBytes, isImage } from '../lib/utils'
import { Dialog } from './Dialog'

interface AttachmentsProps {
  attachments: Attachment[]
  onRemove?: (attachment: Attachment) => void
}

export function Attachments({ attachments, onRemove }: AttachmentsProps) {
  const [preview, setPreview] = useState<Attachment | null>(null)
  if (attachments.length === 0) return null
  return (
    <>
      <div className="post-attachments">
        {attachments.map((attachment) => {
          const url = apiUrl(attachment.url ?? `/media/${attachment.id}`)
          if (isImage(attachment.mime_type)) {
            return (
              <div key={attachment.id} className="attachment-wrap w-fit">
                <button
                  type="button"
                  className="w-fit text-left"
                  onClick={() => setPreview(attachment)}
                  aria-label={`Open image ${attachment.filename}`}
                >
                  <img
                    className="post-image"
                    src={url}
                    alt={attachment.filename}
                    loading="lazy"
                    decoding="async"
                  />
                </button>
                {onRemove && (
                  <button
                    type="button"
                    className="attachment-remove"
                    onClick={() => onRemove(attachment)}
                    aria-label={`Remove ${attachment.filename}`}
                  >
                    <X size={11} />
                  </button>
                )}
              </div>
            )
          }
          return (
            <div key={attachment.id} className="attachment-wrap">
              <a
                href={url}
                className="file-row"
                download={attachment.filename}
                target="_blank"
                rel="noreferrer noopener"
              >
                <FileIcon size={14} aria-hidden="true" />
                <span className="file-name">{attachment.filename}</span>
                <span className="file-size">{formatBytes(attachment.size_bytes)}</span>
                <Download size={12} aria-hidden="true" />
              </a>
              {onRemove && (
                <button
                  type="button"
                  className="attachment-remove file-remove"
                  onClick={() => onRemove(attachment)}
                  aria-label={`Remove ${attachment.filename}`}
                >
                  <X size={11} />
                </button>
              )}
            </div>
          )
        })}
      </div>
      <Dialog
        open={Boolean(preview)}
        onClose={() => setPreview(null)}
        title={preview?.filename ?? 'Image'}
        size="wide"
        bodyClassName="flex items-center justify-center"
      >
        {preview && (
          <img
            src={apiUrl(preview.url ?? `/media/${preview.id}`)}
            alt={preview.filename}
            style={{ maxWidth: '100%', maxHeight: '76dvh', objectFit: 'contain' }}
          />
        )}
      </Dialog>
    </>
  )
}
