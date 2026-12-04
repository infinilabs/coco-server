import {
  ArrowLeftOutlined,
  BoldOutlined,
  CheckOutlined,
  ClusterOutlined,
  CopyOutlined,
  DiffOutlined,
  DownloadOutlined,
  EditOutlined,
  EyeOutlined,
  HistoryOutlined,
  LikeFilled,
  LikeOutlined,
  LineOutlined,
  LinkOutlined,
  RobotOutlined,
  SendOutlined,
  StarFilled,
  StarOutlined,
  TagsOutlined,
  UnorderedListOutlined,
  ItalicOutlined,
  StrikethroughOutlined,
  CodeOutlined,
  TableOutlined,
  FileTextOutlined,
  FileSyncOutlined,
  PaperClipOutlined,
  RollbackOutlined} from '@ant-design/icons';
import {
  Avatar,
  Button,
  Collapse,
  Divider,
  Drawer,
  Empty,
  Input,
  List,
  Modal,
  Popconfirm,
  Popover,
  Select,
  Space,
  Result,
  Spin,
  Switch,
  Tag,
  Tooltip,
  Typography,
  Upload
} from 'antd';
import { useEffect, useMemo, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import { useNavigate, useParams, useSearchParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import Markdown from '@/components/DocumentDrawer/Markdown';
import { uploadAttachment } from '@/service/api/ai-search';
import {
  createWikiBookmark,
  createWikiEntity,
  createWikiLike,
  deleteWikiBookmark,
  deleteWikiLike,
  exportWikiSkillMd,
  getArticleBacklinks,
  getWikiArticle,
  getWikiArticleVersions,
  restoreWikiArticleVersion,
  getWikiArticleMaterials,
  getWikiArticleAttachments,
  getWikiEntity,
  relinkWikiArticle,
  rewriteWikiArticle,
  searchWikiBookmarks,
  searchWikiEntities,
  searchWikiLikes,
  updateWikiArticle,
  updateWikiArticleAttachments,
  updateWikiArticleStatus,
  type WikiEntityBacklink
} from '@/service/api';
import {
  parseStructuredContent,
  parseWikiLink,
  parseWikilinkInner,
  plainDisplayText,
  splitCitationBlock,
  linkifyCitations,
  shortUrlLabel,
  splitUrlTokens,
  type CitationRef
} from '../shared/content';
import { WikiLinkTag, renderInlineWikiLinks } from '../shared/WikiLinkTag';
import { EntityHoverCard } from '../shared/EntityHoverCard';
import { EntityArticleSections } from '../components/EntityArticleSections';
import { EntityDetailDrawer } from '../components/EntityDetailDrawer';
import { WikiVditorEditor } from '../components/WikiVditorEditor';
import { diffLines } from '../shared/diff';
import { AIEditModal } from '../components/AIEditModal';
import { ArticleComments } from '../components/ArticleComments';
import { recordRecentArticle } from '../shared/recent';
import { ArticleOutline } from '../components/ArticleOutline';
import { useAppSelector } from '@/hooks/business/useStore';
import { selectUserInfo } from '@/store/slice/auth';
import { getDarkMode } from '@/store/slice/theme';
import { useAuth } from '@/hooks/business/auth';
import { WikiShell } from '../components/WikiShell';

const CHANGE_TYPE_COLOR: Record<string, string> = {
  'ai-generated': 'purple',
  'human-edited': 'blue',
  'auto-updated': 'orange'
};

// right-rail outline visibility, persisted per browser — the rail (outline +
// metadata card) gives way to reading width when the reader wants it back
const OUTLINE_COLLAPSED_KEY = 'wiki:outline-collapsed';

/** allowed forward transitions of the article status machine */
const NEXT_STATUS: Partial<Record<string, { to: string; labelKey: string }[]>> = {
  draft: [{ to: 'reviewed', labelKey: 'page.wiki.article.submitReview' }],
  reviewed: [{ to: 'published', labelKey: 'page.wiki.article.publish' }],
  published: [{ to: 'archived', labelKey: 'page.wiki.article.archive' }]
};

function Section({ title, children }: { readonly title: string; readonly children: React.ReactNode }) {
  return (
    <div className='mb-6'>
      <div className='wiki-section-label'>{title}</div>
      {children}
    </div>
  );
}

/** evidence text with inline URL tokens collapsed into short anchors —
 * the verbatim long link adds nothing to the reading surface */
function LinkifiedText({ text }: { text: string }) {
  const tokens = splitUrlTokens(text);
  if (tokens.length === 1 && 'text' in tokens[0]) return <>{text}</>;
  return (
    <>
      {tokens.map((tk, i) =>
        'url' in tk ? (
          <a
            key={i}
            className='wiki-pop-url'
            href={/^https?:\/\//i.test(tk.url) ? tk.url : `https://${tk.url}`}
            rel='noreferrer'
            target='_blank'
          >
            {shortUrlLabel(tk.url)}
          </a>
        ) : (
          <span key={i}>{tk.text}</span>
        )
      )}
    </>
  );
}

/** interactive [n] citation marker of compiled prose: hover floats the
 * source claim (with the verbatim excerpt), click opens the document */
function CitationChip({ n, citation }: { n: number; citation?: CitationRef }) {
  const { t } = useTranslation();
  if (!citation) {
    // marker without a parsed claim (stale index) — keep it readable, no popover
    return <sup className='wiki-cite-chip wiki-cite-chip-plain'>{n}</sup>;
  }
  const content = (
    <div className='wiki-cite-pop'>
      <div className='wiki-cite-pop-claim'>
        <LinkifiedText text={citation.claim} />
      </div>
      {citation.excerpt && (
        <div className='wiki-cite-pop-excerpt'>
          {/* raw evidence can be a whole CSV row — the popover hints at the
              source, the full text lives one click away in the document */}
          <LinkifiedText
            text={(() => {
              const ex = plainDisplayText(citation.excerpt || '');
              return ex.length > 220 ? `${ex.slice(0, 220)}…` : ex;
            })()}
          />
        </div>
      )}
      {citation.docId && (
        <a
          className='wiki-cite-pop-link'
          href={`#/preview/document/${citation.docId}${citation.q ? `?q=${citation.q}` : ''}`}
        >
          {t('page.wiki.article.openSource')} →
        </a>
      )}
    </div>
  );
  return (
    <Popover content={content} mouseEnterDelay={0.15} placement='top' rootClassName='wiki-cite-popover'>
      <sup className='wiki-cite-chip' data-cite={citation.n}>
        {citation.n}
      </sup>
    </Popover>
  );
}

function RelatedList({
  items,
  color,
  resolve,
  onOpen
}: {
  readonly items: string[];
  readonly color: string;
  readonly resolve: (type: string, name: string) => boolean;
  readonly onOpen: (type: string, name: string) => void;
}) {
  return (
    <Space
      wrap
      size={4}
    >
      {items.map(entry => {
        const link = parseWikiLink(entry);
        if (link) {
          return (
            <WikiLinkTag
              key={entry}
              label={link.label}
              resolved={resolve(link.type, link.label)}
              type={link.type}
              onClick={() => onOpen(link.type, link.label)}
            />
          );
        }
        return (
          <Tag
            color={color}
            key={entry}
          >
            {entry}
          </Tag>
        );
      })}
    </Space>
  );
}

export function Component() {
  const { t } = useTranslation();
  const { id } = useParams();
  const nav = useNavigate();
  const [searchParams] = useSearchParams();
  const kbId = searchParams.get('kb') || '';
  const userInfo = useAppSelector(selectUserInfo);
  const darkMode = useAppSelector(getDarkMode);
  const canEditArticle = useAuth().hasAuth('coco#wiki_article/update');

  const [article, setArticle] = useState<Api.Wiki.Article | null>(null);
  const [materials, setMaterials] = useState<Api.Wiki.ArticleMaterial[]>([]);
  // page-level attachments: files hung on the wiki page itself (N per page)
  const [pageAttachments, setPageAttachments] = useState<Api.Wiki.WikiArticleAttachment[]>([]);
  const [attUploading, setAttUploading] = useState(false);
  const [loading, setLoading] = useState(true);
  const [notFound, setNotFound] = useState(false);
  const [editing, setEditing] = useState(false);
  const contentRef = useRef<any>(null);
  // entity picker options for the wikilink tool (loaded once per edit session)
  const [entityOptions, setEntityOptions] = useState<{ value: string; type: string; aliasOf?: string }[]>([]);
  // history stack: programmatic insertions break the textarea's native undo,
  // so the editor keeps its own snapshots (Ctrl+Z / Ctrl+Y)
  const undoStack = useRef<{ content: string; caret: number }[]>([]);
  const undoIdx = useRef(-1);
  // [[ wikilink autocomplete state: where the bracket opened and the query
  // typed so far
  const [wlAc, setWlAc] = useState<{ start: number; caret: number; query: string } | null>(null);
  const [wlIdx, setWlIdx] = useState(0);
  const [uploadingImages, setUploadingImages] = useState(false);

  // paste an image from the clipboard: upload it and drop a markdown
  // image at the cursor — the round trip (upload → insert → render) is
  // one seamless paste
  const uploadAndInsertImages = async (files: File[], caret: number) => {
    if (!files.length) return;
    setUploadingImages(true);
    try {
      const res: any = await uploadAttachment(files);
      const ids: string[] = res?.data?.attachments || res?.attachments || [];
      if (!ids.length) throw new Error('no attachment ids');
      const snippets = ids.map((id, i) => {
        const name = files[i]?.name?.replace(/\.[^.]+$/, '') || `image-${i + 1}`;
        return `![${name}](/attachment/${id})`;
      });
      const base = draft.content?.slice(0, caret) ?? '';
      const tail = draft.content?.slice(caret) ?? '';
      const next = `${base}\n${snippets.join('\n')}\n${tail}`;
      setDraft(d => ({ ...d, content: next }));
      window.$message?.success(t('page.wiki.editor.imageUploaded', { count: ids.length }));
    } catch (err) {
      window.$message?.error(t('page.wiki.editor.imageFailed'));
    } finally {
      setUploadingImages(false);
    }
  };

  const onContentPaste = (e: React.ClipboardEvent<HTMLTextAreaElement>) => {
    const files: File[] = [];
    const items = e.clipboardData?.items;
    for (let i = 0; items && i < items.length; i++) {
      const item = items[i];
      if (item.kind === 'file' && item.type.startsWith('image/')) {
        const f = item.getAsFile();
        if (f) files.push(f);
      }
    }
    if (!files.length) return;
    e.preventDefault();
    const caret = (e.currentTarget as HTMLTextAreaElement).selectionStart ?? draft.content?.length ?? 0;
    uploadAndInsertImages(files, caret);
  };

  // wrap the selection (or drop a placeholder at the cursor) in the given markers
  const insertAround = (before: string, after: string, placeholder: string) => {
    const el = contentRef.current?.resizableTextArea?.textArea as HTMLTextAreaElement | undefined;
    if (!el) return;
    const start = el.selectionStart ?? draft.content?.length ?? 0;
    const end = el.selectionEnd ?? start;
    const selected = draft.content?.slice(start, end) || '';
    const inserted = `${before}${selected || placeholder}${after}`;
    const next = `${draft.content?.slice(0, start) ?? ''}${inserted}${draft.content?.slice(end) ?? ''}`;
    setDraft(d => ({ ...d, content: next }));
    requestAnimationFrame(() => {
      el.focus();
      const caret = start + before.length + (selected || placeholder).length;
      el.setSelectionRange(caret, caret);
    });
  };

  // history stack maintenance — programmatic insertions call this too
  const pushHistory = (content: string, caret: number) => {
    const stack = undoStack.current;
    if (stack[undoIdx.current]?.content === content) return;
    stack.splice(undoIdx.current + 1);
    stack.push({ content, caret });
    if (stack.length > 80) stack.shift();
    undoIdx.current = stack.length - 1;
  };

  const applyHistory = (entry: { content: string; caret: number }) => {
    setDraft(d => ({ ...d, content: entry.content }));
    requestAnimationFrame(() => {
      const el = contentRef.current?.resizableTextArea?.textArea as HTMLTextAreaElement | undefined;
      if (el) {
        el.focus();
        el.setSelectionRange(entry.caret, entry.caret);
      }
    });
  };

  const undo = () => {
    if (undoIdx.current <= 0) return;
    undoIdx.current -= 1;
    applyHistory(undoStack.current[undoIdx.current]);
  };

  const redo = () => {
    if (undoIdx.current >= undoStack.current.length - 1) return;
    undoIdx.current += 1;
    applyHistory(undoStack.current[undoIdx.current]);
  };

  // content edits: push history + track [[ autocomplete state
  const handleContentChange = (e: React.ChangeEvent<HTMLTextAreaElement>) => {
    const value = e.target.value;
    const caret = e.target.selectionStart ?? value.length;
    setDraft(d => ({ ...d, content: value }));
    pushHistory(value, caret);
    const upto = value.slice(0, caret);
    const open = upto.lastIndexOf('[[');
    if (open >= 0 && upto.indexOf(']]', open) === -1) {
      setWlAc({ start: open, caret, query: upto.slice(open + 2) });
      setWlIdx(0);
    } else {
      setWlAc(null);
    }
  };

  const wlMatches = useMemo(() => {
    if (!wlAc) return [];
    const q = wlAc.query.toLowerCase();
    return entityOptions.filter(o => o.value.toLowerCase().includes(q)).slice(0, 8);
  }, [wlAc, entityOptions]);

  const pickWikilink = (ent: { value: string; type: string }) => {
    if (!wlAc) return;
    const content = draft.content ?? '';
    const before = content.slice(0, wlAc.start);
    const after = content.slice(wlAc.caret);
    const link = `[[${ent.type || 'concept'}:${ent.value}]]`;
    const next = `${before}${link}${after}`;
    const caret = wlAc.start + link.length;
    setDraft(d => ({ ...d, content: next }));
    pushHistory(next, caret);
    setWlAc(null);
    requestAnimationFrame(() => {
      const el = contentRef.current?.resizableTextArea?.textArea as HTMLTextAreaElement | undefined;
      if (el) {
        el.focus();
        el.setSelectionRange(caret, caret);
      }
    });
  };

  // editor keymap: autocomplete navigation, Ctrl+S/B/I, undo/redo, list
  // continuation
  const onEditorKeyDown = (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
    const el = e.currentTarget;
    if (wlAc && wlMatches.length) {
      if (e.key === 'ArrowDown') {
        e.preventDefault();
        setWlIdx(i => (i + 1) % wlMatches.length);
        return;
      }
      if (e.key === 'ArrowUp') {
        e.preventDefault();
        setWlIdx(i => (i - 1 + wlMatches.length) % wlMatches.length);
        return;
      }
      if (e.key === 'Enter' || e.key === 'Tab') {
        e.preventDefault();
        pickWikilink(wlMatches[wlIdx % wlMatches.length]);
        return;
      }
    }
    if (e.key === 'Escape') {
      setWlAc(null);
      return;
    }
    const meta = e.ctrlKey || e.metaKey;
    if (meta && e.key.toLowerCase() === 's') {
      e.preventDefault();
      if (!saving) save();
      return;
    }
    if (meta && e.key.toLowerCase() === 'b') {
      e.preventDefault();
      insertAround('**', '**', t('page.wiki.editor.text'));
      return;
    }
    if (meta && e.key.toLowerCase() === 'i') {
      e.preventDefault();
      insertAround('*', '*', t('page.wiki.editor.text'));
      return;
    }
    if (meta && !e.shiftKey && e.key.toLowerCase() === 'z') {
      e.preventDefault();
      undo();
      return;
    }
    if (meta && (e.key.toLowerCase() === 'y' || (e.shiftKey && e.key.toLowerCase() === 'z'))) {
      e.preventDefault();
      redo();
      return;
    }
    // list continuation: Enter at the end of a list item opens the next one
    if (e.key === 'Enter' && !e.shiftKey && !meta) {
      const caret = el.selectionStart ?? 0;
      const content = draft.content ?? '';
      const upto = content.slice(0, caret);
      const line = upto.slice(upto.lastIndexOf('\n') + 1);
      const m = line.match(/^(\s*)([-*]|\d+\.)\s+(.+)$/);
      if (m) {
        e.preventDefault();
        const marker = /^\d+\./.test(m[2]) ? `${parseInt(m[2], 10) + 1}. ` : `${m[2]} `;
        const insert = `\n${m[1]}${marker}`;
        const next = `${content.slice(0, caret)}${insert}${content.slice(caret)}`;
        setDraft(d => ({ ...d, content: next }));
        pushHistory(next, caret + insert.length);
        requestAnimationFrame(() => {
          el.setSelectionRange(caret + insert.length, caret + insert.length);
        });
      }
    }
  };

  const onExportMarkdown = () => {
    if (!article) return;
    const blob = new Blob([article.content || ''], { type: 'text/markdown;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = `${article.title || 'article'}.md`;
    a.click();
    URL.revokeObjectURL(url);
  };
  // skill pages interoperate with external agent runtimes through the
  // SKILL.md interchange format — the backend renders frontmatter + steps
  const [exportingSkill, setExportingSkill] = useState(false);
  const onExportSkillMd = () => {
    if (!id || !article) return;
    setExportingSkill(true);
    exportWikiSkillMd(id)
      .then(md => {
        if (!md) return;
        const blob = new Blob([md], { type: 'text/markdown;charset=utf-8' });
        const url = URL.createObjectURL(blob);
        const a = document.createElement('a');
        a.href = url;
        a.download = `SKILL-${(article.title || 'skill').toLowerCase().replace(/\s+/g, '-')}.md`;
        a.click();
        URL.revokeObjectURL(url);
        window.$message?.success(t('page.wiki.article.exportSkillMdDone'));
      })
      .finally(() => setExportingSkill(false));
  };
  // tenant sharing (LLM-wiki P3): a published skill flagged scope=tenant
  // joins every assistant's tier-1 index read-only — flip rides the
  // standard article update, the review gate is untouched
  const [sharingSkill, setSharingSkill] = useState(false);
  const onToggleSkillShare = (checked: boolean) => {
    if (!id || !article || sharingSkill) return;
    setSharingSkill(true);
    const skill = { ...((article as any).skill || {}), scope: checked ? 'tenant' : '' };
    updateWikiArticle(id, { skill } as any)
      .then(() => {
        setArticle({ ...(article as any), skill });
        window.$message?.success(t(checked ? 'page.wiki.article.shareSkillOn' : 'page.wiki.article.shareSkillOff'));
      })
      .finally(() => setSharingSkill(false));
  };
  const [saving, setSaving] = useState(false);
  const [preview, setPreview] = useState(false);
  const [versionsOpen, setVersionsOpen] = useState(false);
  const [outlineCollapsed, setOutlineCollapsed] = useState(() => localStorage.getItem(OUTLINE_COLLAPSED_KEY) === '1');
  const toggleOutline = () => {
    setOutlineCollapsed(v => {
      localStorage.setItem(OUTLINE_COLLAPSED_KEY, v ? '0' : '1');
      return !v;
    });
  };
  const [versions, setVersions] = useState<Api.Wiki.Version[]>([]);
  const [versionView, setVersionView] = useState<Api.Wiki.Version | null>(null);
  const [diffPair, setDiffPair] = useState<{ older: Api.Wiki.Version; newer: Api.Wiki.Version } | null>(null);
  const [aiEditOpen, setAiEditOpen] = useState(false);
  const [rewriting, setRewriting] = useState(false);
  const [bookmarkId, setBookmarkId] = useState<string | null>(null);
  const [likeId, setLikeId] = useState<string | null>(null);
  const [likeCount, setLikeCount] = useState(0);

  // edit form state (kept flat — the form is a single record)
  const [draft, setDraft] = useState<Partial<Api.Wiki.Article>>({});

  // whole-page REFINE rewrite from the page's own source claims; a version
  // snapshot keeps it revertable, so a plain confirm is enough
  const onRewriteFull = () => {
    if (!id) return;
    setRewriting(true);
    rewriteWikiArticle(id)
      .then(res => {
        if (res?.rewritten) {
          window.$message?.success(t('page.wiki.article.rewriteDone'));
          fetchArticle();
        } else {
          window.$message?.warning(t('page.wiki.article.rewriteNoModel', { reason: res?.reason || '' }));
        }
      })
      .finally(() => setRewriting(false));
  };

  const fetchArticle = () => {
    if (!id) return;
    setLoading(true);
    getWikiArticle(id)
      .then(res => {
        const a = res as any as Api.Wiki.Article | null;
        setArticle(a);
        setNotFound(!a);
        setLoading(false);
      })
      .catch(() => {
        setArticle(null);
        setNotFound(true);
        setLoading(false);
      });
    getWikiArticleMaterials(id)
      .then(m => setMaterials(m as Api.Wiki.ArticleMaterial[]))
      .catch(() => {});
    getWikiArticleAttachments(id)
      .then(a => {
        const list = (a as Api.Wiki.WikiArticleAttachment[]) || [];
        pageAttIdsRef.current = list.map(x => x.id);
        setPageAttachments(list);
      })
      .catch(() => {});
  };

  useEffect(fetchArticle, [id]);

  // page-level attachments: upload N files at once (ids append to the
  // page's list) and remove one — both go through the wholesale PUT, so
  // concurrent uploads serialize on a chain and the current id list rides
  // in a ref (closures would see stale state mid-chain and overwrite each
  // other's ids)
  const pageAttIdsRef = useRef<string[]>([]);
  const attachChain = useRef<Promise<void>>(Promise.resolve());
  const applyAttachmentIds = async (ids: string[]) => {
    if (!article?.id) return;
    const next = await updateWikiArticleAttachments(article.id, ids);
    const resolved = (next?.attachments || []) as Api.Wiki.WikiArticleAttachment[];
    pageAttIdsRef.current = resolved.map(a => a.id);
    setPageAttachments(resolved);
  };
  const attachFiles = (fileList: any[]) => {
    const files = (fileList || []).filter(Boolean);
    if (!files.length) return;
    setAttUploading(true);
    attachChain.current = attachChain.current
      .then(async () => {
        const res: any = await uploadAttachment(files);
        const ids: string[] = res?.data?.attachments || res?.attachments || [];
        if (!ids.length) throw new Error('no attachment ids');
        await applyAttachmentIds([...pageAttIdsRef.current, ...ids]);
        window.$message?.success(t('page.wiki.article.attachments.uploaded', { count: ids.length }));
      })
      .catch(() => {
        window.$message?.error(t('page.wiki.article.attachments.uploadFailed'));
      })
      .finally(() => setAttUploading(false));
  };

  const detachAttachment = (attId: string) => {
    applyAttachmentIds(pageAttIdsRef.current.filter(x => x !== attId)).catch(() => {
      window.$message?.error(t('page.wiki.article.attachments.removeFailed'));
    });
  };

  useEffect(() => {
    if (article?.id) {
      recordRecentArticle({ id: article.id, title: article.title, kb_id: kbId || article.kb_id });
    }
  }, [article?.id]);

  // "What links here": live pages referencing this article through wikilinks
  const [backlinks, setBacklinks] = useState<WikiEntityBacklink[]>([]);
  useEffect(() => {
    if (!article?.id) return;
    getArticleBacklinks(article.id)
      .then(res => setBacklinks(res.items))
      .catch(() => setBacklinks([]));
  }, [article?.id]);

  useEffect(() => {
    if (!id) return;
    searchWikiBookmarks().then(res => {
      const hit = (((res as any)?.data || []) as any[]).find(b => b.article_id === id);
      setBookmarkId(hit?.id ?? null);
    });
    searchWikiLikes(id).then(res => {
      const likes = ((res as any)?.data || []) as any[];
      setLikeCount(likes.length);
      const mine = likes.find(l => l.user_id && l.user_id === userInfo?.id);
      setLikeId(mine?.id ?? null);
    });
  }, [id]);

  const toggleBookmark = () => {
    if (!id) return;
    if (bookmarkId) {
      deleteWikiBookmark(bookmarkId).then(() => setBookmarkId(null));
    } else {
      createWikiBookmark(id).then(res => setBookmarkId(((res as any)?._id as string) || null));
    }
  };

  // dangling wikilink repair (phase O2): unresolved [[type:name]] links can
  // be turned into proposed entities in one click, then relinked
  const unresolvedLinks = useMemo(
    () => (article?.linked_pages || []).filter(lp => !lp.entity_id),
    [article?.linked_pages]
  );
  // save-time lint (LLM-wiki P0): dead links already own the repair banner
  // above — the lint strip surfaces the rest (thin body, missing sources)
  const lintWarnings = useMemo(
    () => (article?.lint || []).filter(w => w.code !== 'dead_link'),
    [article?.lint]
  );
  const [repairOpen, setRepairOpen] = useState(false);
  const [repairing, setRepairing] = useState(false);
  // entity capsules without a curated page open the detail drawer in place
  // (the graph deep-link sent readers off mid-article context)
  const [capsuleEntityId, setCapsuleEntityId] = useState<string | null>(null);

  // ground a one-sentence description for a proposed entity in the article's
  // own body (the first sentence naming it, else the article summary) —
  // mirroring the backend promotion grounding. Without this, a one-click
  // repair lands a name-only bare shell that circles back through the
  // entity_enrich governance queue.
  const describeEntity = (name: string): string => {
    const fallback = (article?.summary || '').trim();
    const content = article?.content || '';
    const lower = name.toLowerCase();
    if (content) {
      const sentences = content.split(/(?<=[。！？!?.\n])/);
      for (const raw of sentences) {
        const claim = raw
          .replace(/\[\[([^\]|]+)\]\]/g, '$1')
          .replace(/\[\[[^\]]+\|([^\]]+)\]\]/g, '$1')
          .trim();
        if (claim && claim.toLowerCase().includes(lower)) {
          return claim.length > 160 ? claim.slice(0, 160) + '…' : claim;
        }
      }
    }
    return fallback ? (fallback.length > 160 ? fallback.slice(0, 160) + '…' : fallback) : '';
  };

  const runRepair = async () => {
    if (!article?.id || unresolvedLinks.length === 0) return;
    setRepairing(true);
    let okCount = 0;
    try {
      const results = await Promise.all(
        unresolvedLinks.map(lp => {
          const description = describeEntity(lp.name);
          return createWikiEntity({
            name: lp.name,
            type: lp.type || 'concept',
            description: description || undefined,
            kb_id: kbId || undefined,
            lenient: true,
          })
            .then(res => ({ name: lp.name, ok: Boolean((res as any)?._id) }))
            .catch(() => ({ name: lp.name, ok: false }));
        })
      );
      okCount = results.filter(r => r.ok).length;
      await relinkWikiArticle(article.id);
    } finally {
      // always release the modal — a failed relink must not wedge the button
      setRepairing(false);
    }
    setRepairOpen(false);
    if (okCount > 0) {
      window.$message?.success(t('page.wiki.repair.success', { count: okCount }));
      fetchArticle();
    } else {
      window.$message?.error(t('page.wiki.repair.failed'));
    }
  };

  const toggleLike = () => {
    if (!id) return;
    if (likeId) {
      deleteWikiLike(likeId).then(() => {
        setLikeId(null);
        setLikeCount(c => Math.max(0, c - 1));
      });
    } else {
      createWikiLike(id).then(res => {
        const newId = ((res as any)?._id as string) || null;
        if (newId) {
          setLikeId(newId);
          setLikeCount(c => c + 1);
        }
      });
    }
  };

  // compiled-topic citations: the 来源主张 tail and the per-section
  // `> 来源：` lines become data — provenance lives on the interactive [n]
  // chips, the reading body stays clean
  const citationInfo = useMemo(
    () =>
      article
        ? // sources feed the agent-compiled `[Doc: <file>]` markers — without
          // them those markers render as plain text instead of cite chips
          splitCitationBlock(article.content, article.sources)
        : { body: '', claims: [] as CitationRef[] },
    [article?.content, article?.sources]
  );
  const structured = useMemo(
    () => (article ? parseStructuredContent(linkifyCitations(citationInfo.body)) : null),
    [citationInfo.body]
  );

  // wikilink capsules (ontology O4): [[type:name]] in the content resolves
  // against linked_pages saved with the article — resolved links render as
  // colored capsules, unresolved ones as dashed gray with a repair hint
  const linkIndex = useMemo(() => {
    const m = new Map<string, Api.Wiki.LinkedPage>();
    for (const lp of article?.linked_pages || []) {
      m.set(`${lp.type}:${lp.name}`, lp);
    }
    return m;
  }, [article?.linked_pages]);

  const resolveWikiLink = useCallback(
    (type: string, name: string) => Boolean(linkIndex.get(`${type}:${name}`)?.entity_id),
    [linkIndex]
  );

  const openWikiLink = useCallback(
    (type: string, name: string) => {
      const lp = linkIndex.get(`${type}:${name}`);
      if (!lp?.entity_id) {
        // unresolved: offer the existing one-click repair flow
        setRepairOpen(true);
        return;
      }
      const entityId = lp.entity_id;
      getWikiEntity(entityId).then(entity => {
        if (entity?.article_id) {
          nav(`/wiki/article/${entity.article_id}?kb=${kbId || article?.kb_id || ''}`);
        } else {
          // no curated page yet: open the entity detail drawer in place —
          // the graph stays reachable from the drawer's header actions
          setCapsuleEntityId(entityId);
        }
      });
    },
    [linkIndex, kbId, article?.kb_id, nav]
  );

  // hover card for resolved wikilink capsules: type/status/aliases at a
  // glance plus the jump — fetched lazily on first hover, cached per id
  const entityHoverCard = useCallback(
    (entityId: string, type: string, onOpen: () => void) => {
      const statusLabel: Record<string, string> = {
        proposed: t('page.wiki.status.proposed'),
        reviewed: t('page.wiki.status.reviewed'),
        published: t('page.wiki.status.published'),
        retired: 'retired'
      };
      return (
        <EntityHoverCard entityId={entityId} type={type} statusLabel={statusLabel} detailsLabel={t('page.wiki.entity.hoverDetails')} onOpen={onOpen} />
      );
    },
    [t]
  );

  // rewrite wikilinks into #wikilink anchors so they survive the markdown
  // pipeline; renderLink turns them back into capsules at render time.
  // Bare `[[name]]` links rewrite with an empty type — resolution is by
  // name (linked_pages stores them with type ""), same as the backend parser.
  // Fenced blocks and inline code spans are left untouched: a capsule inside
  // code renders as a raw anchor URL and reads as broken prose.
  const rewriteWikiLinks = useCallback((raw: string) => {
    return raw
      .split('```')
      .map((seg, i) =>
        i % 2 === 1
          ? seg
          : seg.replace(/(`[^`\n]+`)|\[\[([^\[\]]+)]]/g, (match, code: string, inner: string, offset: number, full: string) => {
              if (code) return code;
              // Coco config template syntax `$[[env.VAR]]` is a variable
              // reference, not a wikilink — leave it untouched.
              if (offset > 0 && full[offset - 1] === '$') return match;
              const link = parseWikilinkInner(inner);
              if (!link) return match;
              return `[${link.label}](#wikilink?t=${encodeURIComponent(link.type)}&n=${encodeURIComponent(link.label)})`;
            })
      )
      .join('```');
  }, []);
  const mainContent = useMemo(() => rewriteWikiLinks(structured?.mainContent ?? ''), [structured?.mainContent, rewriteWikiLinks]);

  const renderWikiLink = useCallback(
    (href: string) => {
      // compiled-topic citation chip: [n] markers hover their source claim
      // and click through to the cited document
      if (href.startsWith('#cite-')) {
        const n = Number(href.slice('#cite-'.length));
        return <CitationChip citation={citationInfo.claims.find(c => c.n === n)} n={n} />;
      }
      if (!href.startsWith('#wikilink?')) return undefined;
      const params = new URLSearchParams(href.slice('#wikilink?'.length));
      const type = params.get('t') || '';
      const label = params.get('n') || '';
      const lp = linkIndex.get(`${type}:${label}`);
      return (
        <WikiLinkTag
          label={label}
          resolved={resolveWikiLink(type, label)}
          type={type}
          onClick={() => openWikiLink(type, label)}
          popover={lp?.entity_id ? entityHoverCard(lp.entity_id, type, () => openWikiLink(type, label)) : undefined}
        />
      );
    },
    [resolveWikiLink, openWikiLink, entityHoverCard, linkIndex, citationInfo]
  );

  const currentDiff = useMemo(
    () => (diffPair ? diffLines(diffPair.older.content, diffPair.newer.content) : []),
    [diffPair]
  );

  const openVersions = () => {
    if (!id) return;
    getWikiArticleVersions(id).then(res => setVersions(((res as any) || []) as Api.Wiki.Version[]));
    setVersionsOpen(true);
  };

  const startEdit = () => {
    if (!article) return;
    setDraft({ title: article.title, summary: article.summary, tags: article.tags, content: article.content });
    setEditing(true);
    setPreview(true);
    // wikilink autocomplete pool: the KB's entities (entities are KB-scoped —
    // cross-KB names would never resolve), names plus aliases so typing an
    // alias still finds the entity (resolution is name-then-alias on save)
    searchWikiEntities(undefined, kbId || article.kb_id)
      .then(res => {
        const opts: { value: string; type: string; aliasOf?: string }[] = [];
        for (const e of ((res as any) || []) as Api.Wiki.EntityInfo[]) {
          if (!e.name) continue;
          opts.push({ value: e.name, type: e.type || '' });
          for (const alias of (e.aliases as string[] | undefined) || []) {
            if (alias && alias !== e.name) opts.push({ value: alias, type: e.type || '', aliasOf: e.name });
          }
        }
        setEntityOptions(opts);
      })
      .catch(() => {});
  };

  const save = () => {
    if (!id || !draft.title) return;
    setSaving(true);
    updateWikiArticle(id, draft).then(() => {
      setSaving(false);
      setEditing(false);
      window.$message?.success(t('common.updateSuccess'));
      fetchArticle();
    });
  };

  const transitionStatus = (to: string) => {
    if (!id) return;
    // status is protected on PUT /wiki/article/:id — transitions go
    // through the dedicated status-machine endpoint
    updateWikiArticleStatus(id, to as Api.Wiki.ArticleStatus).then(() => {
      window.$message?.success(t('common.updateSuccess'));
      fetchArticle();
    });
  };

  if (!loading && !article) {
    // the article is gone (deleted, or a stale link from a tree/entity) —
    // a friendly landing with a way back instead of a bare empty icon
    return (
      <WikiShell articleId={id} kbId={kbId}>
        <div className='wiki-article-page min-h-500px flex items-center justify-center'>
          <Result
            status='404'
            title={t('page.wiki.article.notFound')}
            subTitle={t('page.wiki.article.notFoundHint')}
            extra={
              <Button
                type='primary'
                onClick={() => nav(kbId ? `/wiki/kb/${kbId}` : '/wiki/list')}
              >
                {t('common.exception.backToPrev')}
              </Button>
            }
          />
        </div>
      </WikiShell>
    );
  }

  const backTo = () => nav(kbId ? `/wiki/kb/${kbId}` : '/wiki/list');

  return (
    <WikiShell
      articleId={id}
      kbId={kbId}
    >
      <div className='wiki-article-page min-h-500px'>
        {/* page header lives on the shell background; the content below renders in
          its own reading surface so chrome and article stay visually apart */}
        <header className='mb-4 flex flex-wrap items-start justify-between gap-x-6 gap-y-2'>
          <div className='min-w-0 flex flex-1 items-start gap-3'>
            <Button
              icon={<ArrowLeftOutlined />}
              onClick={backTo}
            />
            <div className='min-w-0'>
              <h1 className='m-0 truncate text-22px font-650 leading-30px tracking-[-0.01em]'>
                {article?.title || ''}
              </h1>
              {article && (
                <div className='mt-8px flex flex-wrap items-center gap-6px text-xs'>
                  {article.status && (
                    <span className='wiki-pill'>
                      <i
                        className='wiki-pill-dot'
                        style={{ background: 'currentColor' }}
                      />
                      {t(`page.wiki.status.${article.status}`)}
                    </span>
                  )}
                  {article.page_type && (
                    <span className='wiki-pill wiki-pill-accent'>{t(`page.wiki.pageType.${article.page_type}`)}</span>
                  )}
                  {!!article.maturity && (
                    <span
                      className='wiki-pill'
                      style={{
                        borderColor:
                          (article.maturity.score || 0) >= 0.7 ? 'rgba(82, 196, 26, .45)' : 'rgba(250, 173, 20, .45)',
                        color: (article.maturity.score || 0) >= 0.7 ? '#52c41a' : '#faad14'
                      }}
                      title={t('page.wiki.article.maturityHint')}
                    >
                      {t('page.wiki.article.maturity', {
                        sources: article.maturity.sources || 0,
                        sections: article.maturity.sections || 0,
                        planned: article.maturity.planned || article.maturity.sections || 0
                      })}
                    </span>
                  )}
                  {(article.impact?.answer_hits || 0) > 0 && (
                    <span
                      className='wiki-pill'
                      title={t('page.wiki.article.lint.impactHits', { count: article.impact?.answer_hits })}
                    >
                      {t('page.wiki.article.lint.impactHits', { count: article.impact?.answer_hits })}
                    </span>
                  )}
                  {article.ai_generated && (
                    <span
                      className='wiki-pill'
                      style={{ borderColor: 'rgba(150, 100, 220, .35)', color: '#a06ce0' }}
                    >
                      {`AI · ${t(`page.wiki.confidence.${article.confidence || 'medium'}`)}`}
                    </span>
                  )}
                  {/* aliases stay off the header — compile merges accumulate
                      them without bound (absorbed twins union their aliases
                      in), and a dozen pills drowned the meta row; they remain
                      on the article for title matching */}
                  <span className='color-[var(--wiki-text-3)]'>{`${t('page.wiki.hub.lastUpdated')} ${article.updated_at}`}</span>
                  <span className='ml-auto flex items-center gap-1'>
                    {article.contributors.map(c => (
                      <Avatar
                        key={c.id}
                        size='small'
                      >
                        {c.avatar}
                      </Avatar>
                    ))}
                  </span>
                </div>
              )}
            </div>
          </div>
          {!editing && article && (
            <Space
              wrap
              className='pt-4px'
              size={0}
            >
              <Tooltip title={likeId ? t('page.wiki.like.remove') : t('page.wiki.like.add')}>
                <Button
                  icon={likeId ? <LikeFilled style={{ color: '#1990ff' }} /> : <LikeOutlined />}
                  type='text'
                  onClick={toggleLike}
                >
                  {likeCount > 0 ? likeCount : ''}
                </Button>
              </Tooltip>
              <Tooltip title={bookmarkId ? t('page.wiki.bookmark.remove') : t('page.wiki.bookmark.add')}>
                <Button
                  icon={bookmarkId ? <StarFilled style={{ color: '#faad14' }} /> : <StarOutlined />}
                  type='text'
                  onClick={toggleBookmark}
                />
              </Tooltip>
              {canEditArticle &&
                (NEXT_STATUS[article.status] || []).map(({ to, labelKey }) => (
                  <Tooltip
                    key={to}
                    title={t('page.wiki.article.statusFlowHint')}
                  >
                    <Button
                      icon={<SendOutlined />}
                      type='text'
                      onClick={() => transitionStatus(to)}
                    >
                      {t(labelKey)}
                    </Button>
                  </Tooltip>
                ))}
              <Button
                icon={<HistoryOutlined />}
                type='text'
                onClick={openVersions}
              >
                {t('page.wiki.article.versions')}
              </Button>
              {/* the rail itself only exists at xl+, so the restore button
                  matches that breakpoint; when expanded it shows the collapse
                  affordance's tooltip for symmetry */}
              <Tooltip title={outlineCollapsed ? t('page.wiki.outline.expand') : t('page.wiki.outline.collapse')}>
                <Button
                  aria-pressed={!outlineCollapsed}
                  className='hidden xl:!inline-flex'
                  icon={<UnorderedListOutlined style={outlineCollapsed ? undefined : { color: 'var(--wiki-accent)' }} />}
                  type='text'
                  onClick={toggleOutline}
                />
              </Tooltip>
              <Tooltip title={t('page.wiki.article.copyLink')}>
                <Button
                  icon={<CopyOutlined />}
                  type='text'
                  onClick={() => {
                    navigator.clipboard?.writeText(window.location.href);
                    window.$message?.success(t('page.wiki.article.linkCopied'));
                  }}
                />
              </Tooltip>
              <Tooltip title={t('page.wiki.article.exportMd')}>
                <Button
                  icon={<DownloadOutlined />}
                  type='text'
                  onClick={onExportMarkdown}
                />
              </Tooltip>
              {article.page_type === 'skill' && (
                <Tooltip title={t('page.wiki.article.exportSkillMd')}>
                  <Button
                    icon={<FileTextOutlined />}
                    loading={exportingSkill}
                    type='text'
                    onClick={onExportSkillMd}
                  />
                </Tooltip>
              )}
              {article.page_type === 'skill' && canEditArticle && (
                <Tooltip title={t('page.wiki.article.shareSkillHint')}>
                  <span className='inline-flex items-center gap-6px px-4px'>
                    <Switch
                      checked={(article as any).skill?.scope === 'tenant'}
                      size='small'
                      onChange={onToggleSkillShare}
                    />
                    <span className='text-12px color-[var(--ant-color-text-tertiary)]'>
                      {t('page.wiki.article.shareSkill')}
                    </span>
                  </span>
                </Tooltip>
              )}
              {canEditArticle && (
                <Popconfirm title={t('page.wiki.article.rewriteConfirm')} onConfirm={onRewriteFull}>
                  <Button
                    icon={<FileSyncOutlined />}
                    loading={rewriting}
                    type='text'
                  >
                    {t('page.wiki.article.rewriteFull')}
                  </Button>
                </Popconfirm>
              )}
              {canEditArticle && (
                <Button
                  icon={<RobotOutlined />}
                  type='text'
                  onClick={() => setAiEditOpen(true)}
                >
                  {t('page.wiki.aiEdit.title')}
                </Button>
              )}
              {canEditArticle && (
                <Button
                  className='ml-4px'
                  icon={<EditOutlined />}
                  type='primary'
                  onClick={startEdit}
                >
                  {t('page.wiki.article.edit')}
                </Button>
              )}
            </Space>
          )}
        </header>
        {!article || editing || lintWarnings.length === 0 ? null : (
          <div className='mb-3 flex flex-wrap items-center gap-x-12px gap-y-4px border border-[rgba(250,173,20,.45)] rounded-6px bg-[rgba(250,173,20,.06)] px-12px py-8px'>
            <span className='text-13px color-[#d48806] dark:color-[#e8b339]'>
              {t('page.wiki.article.lint.title')}
            </span>
            {lintWarnings.map((w, i) => (
              <span
                className='text-13px text-gray-500'
                key={`${w.code}:${w.detail || i}`}
              >
                · {w.code === 'thin_content' ? t('page.wiki.article.lint.thinContent') : w.code === 'no_sources' ? t('page.wiki.article.lint.noSources') : w.message}
              </span>
            ))}
          </div>
        )}
        {!article || editing || unresolvedLinks.length === 0 ? null : (
          <div className='mb-3 flex items-center justify-between border border-gray-300 rounded-6px border-dashed px-12px py-8px dark:border-gray-600'>
            <span className='text-13px text-gray-500'>
              {t('page.wiki.repair.hint', { count: unresolvedLinks.length })}
              {unresolvedLinks.slice(0, 5).map(lp => (
                <Tag
                  className='ml-2'
                  key={lp.name}
                >
                  {lp.type ? `${lp.type}:` : ''}
                  {lp.name}
                </Tag>
              ))}
            </span>
            <Button
              ghost
              loading={repairing}
              size='small'
              type='primary'
              onClick={() => setRepairOpen(true)}
            >
              {t('page.wiki.repair.action')}
            </Button>
          </div>
        )}
        <Spin spinning={loading}>
          {!article || editing ? (
            <div className='wiki-window mx-auto max-w-1200px w-full flex flex-col gap-4 px-24px py-20px xl:px-32px xl:py-24px'>
              <Input
                placeholder={t('page.wiki.createArticle.title')}
                size='large'
                value={draft.title}
                onChange={e => setDraft(d => ({ ...d, title: e.target.value }))}
              />
              <Input.TextArea
                placeholder={t('page.wiki.createArticle.summary')}
                rows={2}
                value={draft.summary}
                onChange={e => setDraft(d => ({ ...d, summary: e.target.value }))}
              />
              <Select
                mode='tags'
                open={false}
                placeholder={t('page.wiki.kb.columns.tags')}
                prefix={<TagsOutlined className='mr-1 text-gray-400' />}
                style={{ width: '100%' }}
                suffixIcon={null}
                tokenSeparators={[' ', ',']}
                value={draft.tags || []}
                onChange={tags => setDraft(d => ({ ...d, tags }))}
              />
              <WikiVditorEditor
                darkMode={darkMode}
                entityOptions={entityOptions}
                value={draft.content || ''}
                onChange={content => setDraft(d => ({ ...d, content }))}
              />
              <Space>
                <Button
                  icon={<CheckOutlined />}
                  loading={saving}
                  type='primary'
                  onClick={save}
                >
                  {t('common.confirm')}
                </Button>
                <Button
                  onClick={() => {
                    setEditing(false);
                  }}
                >
                  {t('common.close')}
                </Button>
              </Space>
            </div>
          ) : (
            // left-aligned to the page title: the header text sits after the
            // 32px back button + 12px gap, the card carries the same 44px
            // offset so both left edges land on one vertical line
            <div className='flex flex-row justify-start gap-6 pl-[44px]'>
              <article className='wiki-window wiki-article-body max-w-860px min-w-0 w-full self-start 2xl:max-w-940px'>
                {/* document window chrome: traffic lights + title strip, mrdoc hero mock style */}
                <div className='wiki-window-bar'>
                  <span className='wiki-window-dots'>
                    <i />
                    <i />
                    <i />
                  </span>
                  <span className='wiki-window-title'>{article.title}</span>
                </div>
                <div className='wiki-doc-surface'>
                  {structured && (
                    <>
                      {structured.intro.trim() && (
                        // the lead paragraph(s) before the first section header —
                        // markdown so bold/citations in the draft preamble survive
                        <div className='wiki-article-lead'>
                          <Markdown
                            content={rewriteWikiLinks(structured.intro)}
                            renderLink={renderWikiLink}
                          />
                        </div>
                      )}
                      {structured.definition && (
                        <Section title={t('page.wiki.article.sections.definition')}>
                          <Typography.Paragraph className='text-15px leading-7 !mb-0'>
                            {renderInlineWikiLinks(structured.definition, resolveWikiLink, openWikiLink)}
                          </Typography.Paragraph>
                        </Section>
                      )}
                      {structured.keyCharacteristics.length > 0 && (
                        <Section title={t('page.wiki.article.sections.characteristics')}>
                          <ul className='ml-5 list-disc'>
                            {structured.keyCharacteristics.map(item => (
                              <li key={item}>{renderInlineWikiLinks(item, resolveWikiLink, openWikiLink)}</li>
                            ))}
                          </ul>
                        </Section>
                      )}
                      {structured.applications.length > 0 && (
                        <Section title={t('page.wiki.article.sections.applications')}>
                          <ul className='ml-5 list-disc'>
                            {structured.applications.map(item => (
                              <li key={item}>{renderInlineWikiLinks(item, resolveWikiLink, openWikiLink)}</li>
                            ))}
                          </ul>
                        </Section>
                      )}
                      {structured.relatedConcepts.length > 0 && (
                        <Section title={t('page.wiki.article.sections.relatedConcepts')}>
                          <RelatedList
                            color='geekblue'
                            items={structured.relatedConcepts}
                            resolve={resolveWikiLink}
                            onOpen={openWikiLink}
                          />
                        </Section>
                      )}
                      {structured.relatedEntities.length > 0 && (
                        <Section title={t('page.wiki.article.sections.relatedEntities')}>
                          <RelatedList
                            color='cyan'
                            items={structured.relatedEntities}
                            resolve={resolveWikiLink}
                            onOpen={openWikiLink}
                          />
                        </Section>
                      )}
                      {/* the sources section below renders the same citations
                          as richer cards (locator + excerpt + open-source link);
                          the raw mention blockquotes are only a fallback for
                          articles that carry no stored sources */}
                      {structured.mentions.length > 0 && article.sources.length === 0 && (
                        <Section title={t('page.wiki.article.sections.mentions')}>
                          <div className='flex flex-col gap-8px'>
                            {structured.mentions.map(mention => (
                              <blockquote
                                className='ma-0 border-l-3 rounded-r-8px border-solid py-8px pl-14px pr-14px text-13.5px color-[var(--wiki-text-2)]'
                                key={mention}
                                style={{
                                  borderColor: 'var(--wiki-accent)',
                                  background: 'var(--wiki-accent-softer)'
                                }}
                              >
                                {renderInlineWikiLinks(mention, resolveWikiLink, openWikiLink)}
                              </blockquote>
                            ))}
                          </div>
                        </Section>
                      )}
                      {structured.mainContent.trim() && (() => {
                        // the divider only separates preamble blocks from the
                        // article body — with the compiled lead gone, nothing
                        // precedes mainContent and a lone rule would dangle
                        const hasPreamble =
                          structured.intro.trim().length > 0 ||
                          structured.keyCharacteristics.length > 0 ||
                          structured.applications.length > 0 ||
                          structured.relatedConcepts.length > 0 ||
                          structured.relatedEntities.length > 0 ||
                          structured.mentions.length > 0;
                        return (
                          <>
                            {hasPreamble && <Divider />}
                            <Markdown
                              content={mainContent}
                              renderLink={renderWikiLink}
                            />
                          </>
                        );
                      })()}
                      {/* key entities, aliases, tags, relations and page
                          times live in the right rail's metadata card —
                          attribute display without touching the reading
                          flow */}
                      {/* the verification floor, collapsed: every claim with
                          its document one click away — the prose above shows
                          provenance through the [n] chips, not bulk */}
                      {citationInfo.claims.length > 0 && (
                        <>
                          <Divider />
                          <Collapse
                            ghost
                            items={[
                              {
                                key: 'claims',
                                label: (
                                  <span className='text-13px font-500'>
                                    {t('page.wiki.article.claimsToggle', { count: citationInfo.claims.length })}
                                  </span>
                                ),
                                children: (
                                  <div className='wiki-claims-panel'>
                                    {citationInfo.claims.map(c => (
                                      <div className='wiki-claims-item' key={c.n}>
                                        <span className='wiki-cite-chip wiki-cite-chip-plain'>{c.n}</span>
                                        <span className='wiki-claims-text'>
                                          <LinkifiedText text={c.claim} />
                                        </span>
                                        {c.docId && (
                                          <a className='text-11px' href={`#/preview/document/${c.docId}`}>
                                            {t('page.wiki.article.openSource')}
                                          </a>
                                        )}
                                      </div>
                                    ))}
                                  </div>
                                )
                              }
                            ]}
                          />
                        </>
                      )}
                      {/* source cards only when the interactive citation floor
                          is absent — on compiled pages every document is one
                          click away through the [n] chips and the claims
                          panel, and this list would just repeat them; pages
                          without parsed claims (hand-written) still need it
                          as their only provenance surface */}
                      {citationInfo.claims.length === 0 && (article.sources.length > 0 || materials.length > 0) && (
                        <>
                          <Divider />
                          <Section title={t('page.wiki.article.sections.sources')}>
                            <div className='flex flex-col gap-8px'>
                              {(() => {
                                const byDoc = new Map(
                                  materials.filter(m => m.doc_id).map(m => [m.doc_id, m])
                                );
                                const used = new Set<string>();
                                // web citations open directly; local-file paths
                                // (connector docs) have no browser-reachable URL —
                                // open the in-app preview
                                const linkFor = (docId?: string, url?: string) => {
                                  if (url && /^https?:\/\//i.test(url)) return { href: url, web: true };
                                  if (docId) return { href: `#/preview/document/${docId}`, web: false };
                                  return { href: '', web: false };
                                };
                                const cards = article.sources.map((src, i) => {
                                  if (src.doc_id) used.add(src.doc_id);
                                  const mat = src.doc_id ? byDoc.get(src.doc_id) : undefined;
                                  const { href, web } = linkFor(src.doc_id, src.url);
                                  const title = src.title || mat?.title || src.doc_id;
                                  return (
                                    <div className='wiki-citation' key={`${src.doc_id}-${i}`}>
                                      <span className='wiki-citation-index'>{i + 1}</span>
                                      <div className='min-w-0 flex-1'>
                                        <div className='flex flex-wrap items-center gap-8px'>
                                          {href ? (
                                            <a
                                              className='text-13.5px color-[var(--wiki-text)] font-550'
                                              href={href}
                                              rel='noreferrer'
                                              target={web ? '_blank' : undefined}
                                            >
                                              {title}
                                            </a>
                                          ) : (
                                            <span className='text-13.5px color-[var(--wiki-text)] font-550'>{title}</span>
                                          )}
                                          {(src.source_name || mat?.source_name) && (
                                            <span className='wiki-pill'>{src.source_name || mat?.source_name}</span>
                                          )}
                                          {src.locator && (
                                            <span className='text-11px color-[var(--wiki-text-3)] font-mono'>
                                              {src.locator}
                                            </span>
                                          )}
                                          {mat?.updated && (
                                            <span className='ml-auto text-11px color-[var(--wiki-text-3)]'>
                                              {mat.updated}
                                            </span>
                                          )}
                                        </div>
                                        {(src.excerpt || mat?.excerpt) && (
                                          <div className='mt-4px text-12.5px color-[var(--wiki-text-3)] leading-5'>
                                            {plainDisplayText(src.excerpt || mat?.excerpt || '')}
                                          </div>
                                        )}
                                        {!!mat?.attachments?.length && (
                                          <div className='mt-6px flex flex-col gap-2px'>
                                            {mat.attachments.map(att => (
                                              <a
                                                className='flex items-center gap-6px text-xs text-[var(--ant-color-link)]'
                                                href={`/attachment/${att.id}`}
                                                key={att.id}
                                                rel='noreferrer'
                                                target='_blank'
                                              >
                                                <PaperClipOutlined />
                                                {att.name}
                                                {att.size ? ` (${(att.size / 1024).toFixed(0)} KB)` : ''}
                                                {att.created ? ` · ${att.created}` : ''}
                                              </a>
                                            ))}
                                          </div>
                                        )}
                                      </div>
                                    </div>
                                  );
                                });
                                // materials not covered by stored sources still
                                // deserve a row (missing doc_id etc.)
                                for (const m of materials) {
                                  if (!m.doc_id || used.has(m.doc_id)) continue;
                                  used.add(m.doc_id);
                                  const { href, web } = linkFor(m.doc_id);
                                  cards.push(
                                    <div className='wiki-citation' key={`mat-${m.doc_id}`}>
                                      <span className='wiki-citation-index'>{cards.length + 1}</span>
                                      <div className='min-w-0 flex-1'>
                                        <div className='flex flex-wrap items-center gap-8px'>
                                          {href ? (
                                            <a
                                              className='text-13.5px color-[var(--wiki-text)] font-550'
                                              href={href}
                                              rel='noreferrer'
                                              target={web ? '_blank' : undefined}
                                            >
                                              {m.title || m.doc_id}
                                            </a>
                                          ) : (
                                            <span className='text-13.5px color-[var(--wiki-text)] font-550'>{m.title || m.doc_id}</span>
                                          )}
                                          {m.source_name && <span className='wiki-pill'>{m.source_name}</span>}
                                          {m.updated && (
                                            <span className='ml-auto text-11px color-[var(--wiki-text-3)]'>{m.updated}</span>
                                          )}
                                        </div>
                                        {m.excerpt && (
                                          <div className='mt-4px text-12.5px color-[var(--wiki-text-3)] leading-5'>{m.excerpt}</div>
                                        )}
                                      </div>
                                    </div>
                                  );
                                }
                                return cards;
                              })()}
                            </div>
                          </Section>
                        </>
                      )}
                  {/* page-level attachments: files hung on this wiki page —
                      always rendered, even at 0, so the attach point is
                      discoverable; upload appends, each row removes itself */}
                  <Divider />
                  <Section
                    title={`${t('page.wiki.article.sections.attachments')} (${pageAttachments.length})`}
                  >
                    <div className='flex flex-col gap-6px'>
                      {pageAttachments.length === 0 && (
                        <div className='text-12.5px color-[var(--wiki-text-3)]'>
                          {t('page.wiki.article.attachments.empty')}
                        </div>
                      )}
                      {pageAttachments.map(att => (
                        <div
                          className='flex items-center gap-8px'
                          key={att.id}
                        >
                          <PaperClipOutlined className='color-[var(--wiki-text-3)]' />
                          <a
                            className='text-12.5px text-[var(--ant-color-link)]'
                            href={`/attachment/${att.id}`}
                            rel='noreferrer'
                            target='_blank'
                          >
                            {att.name}
                          </a>
                          <span className='text-11px color-[var(--wiki-text-3)]'>
                            {att.size
                              ? att.size < 1024
                                ? '<1 KB'
                                : `${(att.size / 1024).toFixed(0)} KB`
                              : ''}
                            {att.created ? ` · ${att.created}` : ''}
                          </span>
                          {canEditArticle && (
                            <Popconfirm
                              onConfirm={() => detachAttachment(att.id)}
                              title={t('page.wiki.article.attachments.removeConfirm')}
                            >
                              <a className='ml-auto text-11px text-[var(--ant-color-error)]'>
                                {t('common.delete')}
                              </a>
                            </Popconfirm>
                          )}
                        </div>
                      ))}
                      {canEditArticle && (
                        <Upload
                          beforeUpload={() => false}
                          className='mt-4px'
                          multiple
                          showUploadList={false}
                          onChange={({ fileList }) => {
                            const pending = fileList
                              .map(f => f.originFileObj)
                              .filter(Boolean) as any[];
                            if (pending.length && !attUploading) attachFiles(pending);
                          }}
                        >
                          <Button
                            icon={<PaperClipOutlined />}
                            loading={attUploading}
                            size='small'
                          >
                            {t('page.wiki.article.attachments.upload')}
                          </Button>
                        </Upload>
                      )}
                    </div>
                  </Section>
                    </>
                  )}
                  {/* "What links here": every live page whose wikilinks
                      resolve to this one (health-report anchors); rendered
                      even at 0 so the inbound surface is discoverable */}
                  <Divider />
                  <Section title={`${t('page.wiki.article.sections.backlinks')} (${backlinks.length})`}>
                    <div className='flex flex-col gap-6px'>
                      {backlinks.length === 0 && (
                        <div className='text-12.5px color-[var(--wiki-text-3)]'>
                          {t('page.wiki.article.backlinksEmpty')}
                        </div>
                      )}
                      {backlinks.map(b => (
                        <div className='flex flex-col gap-2px' key={b.article_id}>
                          <div className='flex items-center gap-8px'>
                            <a
                              className='text-12.5px text-[var(--ant-color-link)]'
                              onClick={() => nav(`/wiki/article/${b.article_id}?kb=${article.kb_id}`)}
                            >
                              {b.title}
                            </a>
                            {b.link_name && b.link_name !== b.title && (
                              <span className='text-11px color-[var(--wiki-text-3)]'>↔ {b.link_name}</span>
                            )}
                          </div>
                          {b.snippet && (
                            <div className='text-11.5px color-[var(--wiki-text-3)] line-clamp-2'>{plainDisplayText(b.snippet)}</div>
                          )}
                        </div>
                      ))}
                    </div>
                  </Section>
                  {article.page_type === 'entity' && article.entity_id && (
                    <EntityArticleSections
                      entityId={article.entity_id}
                      kbId={kbId || article.kb_id || ''}
                    />
                  )}
                  <Divider />
                  <ArticleComments
                    articleId={article.id}
                    currentUserId={userInfo?.id || ''}
                    currentUserName={userInfo?.name || ''}
                  />
                </div>
              </article>
              <ArticleOutline
                collapsed={outlineCollapsed}
                // mirror the reading body (claims tail stripped) — raw stored
                // content can carry ghost `### 1. …` lines from legacy wrapped
                // excerpts and they'd pollute the rail
                content={citationInfo.body}
                onToggle={toggleOutline}
                footer={(() => {
                  // the rail metadata card: aliases/tags/entities/relations
                  // and page times — attribute info away from the prose
                  const groups: { label: string; items: ReactNode[] }[] = [];
                  if ((article.key_entities?.length || 0) > 0) {
                    groups.push({
                      label: t('page.wiki.article.keyEntities'),
                      items: article.key_entities!.map(name => (
                        <Tag
                          bordered={false}
                          className='cursor-pointer'
                          key={name}
                          onClick={() => nav(`/wiki/kb/${article.kb_id}?tab=entities&entity=${encodeURIComponent(name)}`)}
                        >
                          {name}
                        </Tag>
                      ))
                    });
                  }
                  if ((article.aliases?.length || 0) > 0) {
                    groups.push({
                      label: t('page.wiki.article.meta.aliases'),
                      items: article.aliases!.map(alias => (
                        <span className='wiki-meta-alias' key={alias}>
                          {alias}
                        </span>
                      ))
                    });
                  }
                  if ((article.tags?.length || 0) > 0) {
                    groups.push({
                      label: t('page.wiki.article.meta.tags'),
                      items: article.tags!.map(tag => (
                        <Tag bordered={false} key={tag}>
                          {tag}
                        </Tag>
                      ))
                    });
                  }
                  const relations = [
                    ...((structured?.relatedEntities ?? []).slice(0, 8).map(name => ({ name, kind: 'entity' as const }))),
                    ...((structured?.relatedConcepts ?? []).slice(0, 8).map(name => ({ name, kind: 'concept' as const })))
                  ].filter(r => r.name);
                  if (relations.length > 0) {
                    groups.push({
                      label: t('page.wiki.article.meta.relations'),
                      items: relations.map(r => (
                        <a
                          className='wiki-meta-rel'
                          key={`${r.kind}:${r.name}`}
                          onClick={e => {
                            e.preventDefault();
                            openWikiLink(r.kind, r.name);
                          }}
                        >
                          {r.name}
                        </a>
                      ))
                    });
                  }
                  if (groups.length === 0 && !article.updated_at && !article.created_at) return null;
                  return (
                    <div className='wiki-meta-card'>
                      {groups.map(g => (
                        <div className='wiki-meta-group' key={g.label}>
                          <div className='wiki-meta-label'>{g.label}</div>
                          <div className='wiki-meta-chips'>{g.items}</div>
                        </div>
                      ))}
                      <div className='wiki-meta-group'>
                        <div className='wiki-meta-label'>{t('page.wiki.article.meta.times')}</div>
                        <div className='text-11px color-[var(--wiki-text-3)] leading-5'>
                          {article.updated_at && (
                            <div>
                              {t('page.wiki.hub.lastUpdated')} {article.updated_at}
                            </div>
                          )}
                          {article.created_at && (
                            <div>
                              {t('page.wiki.article.meta.created')} {article.created_at}
                            </div>
                          )}
                        </div>
                      </div>
                    </div>
                  );
                })()}
              />
            </div>
          )}
        </Spin>

        <EntityDetailDrawer
          entityId={capsuleEntityId}
          kbId={kbId || article?.kb_id || ''}
          open={!!capsuleEntityId}
          onClose={() => setCapsuleEntityId(null)}
          onOpenEntity={id => setCapsuleEntityId(id)}
        />

        <Modal
          cancelText={t('common.cancel')}
          confirmLoading={repairing}
          okText={t('page.wiki.repair.confirm')}
          open={repairOpen}
          title={t('page.wiki.repair.title')}
          onCancel={() => setRepairOpen(false)}
          onOk={runRepair}
        >
          <p className='mb-2 text-gray-500'>{t('page.wiki.repair.description')}</p>
          {unresolvedLinks.map(lp => (
            <Tag key={`${lp.type}:${lp.name}`}>
              {lp.type ? `${lp.type}:` : ''}
              {lp.name}
            </Tag>
          ))}
        </Modal>

        <Drawer
          open={versionsOpen}
          title={t('page.wiki.article.versions')}
          width={560}
          onClose={() => setVersionsOpen(false)}
        >
          <List
            dataSource={versions}
            renderItem={(v, idx) => (
              <List.Item>
                <div className='flex w-full items-center gap-2'>
                  <div className='min-w-0 flex-1'>
                    <div className='flex flex-wrap items-center gap-2'>
                      <Tag color={CHANGE_TYPE_COLOR[v.change_type]}>{t(`page.wiki.changeType.${v.change_type}`)}</Tag>
                      {v.change_type === 'auto-updated' && v.pending && (
                        <Tooltip title={t('page.wiki.article.versionPendingTip')}>
                          <Tag color='orange'>{t('page.wiki.article.versionPending')}</Tag>
                        </Tooltip>
                      )}
                      <span className='text-sm font-medium'>{`v${v.version}`}</span>
                      <span className='text-xs text-gray-400'>{v.created_at}</span>
                      <span className='text-xs text-gray-400'>{v.created_by}</span>
                    </div>
                    {v.change_summary && <div className='mt-1 text-xs text-gray-500'>{v.change_summary}</div>}
                  </div>
                  {/* icon actions inline on the row right edge — antd's
                      List actions slot pads each item ~16px per side, which
                      ate a third of the 480px drawer row */}
                  <div className='flex shrink-0 items-center gap-0.5'>
                    <Tooltip title={t('page.wiki.article.versionView')}>
                      <Button
                        size='small'
                        type='text'
                        className='px-1'
                        icon={<EyeOutlined />}
                        onClick={() => {
                          setVersionView(v);
                        }}
                      />
                    </Tooltip>
                    {(() => {
                      // diff against the previous *live* lineage step — skip
                      // freshness snapshots still awaiting review (their
                      // content never reached the live page, so diffing
                      // against them shows a misleading full rewrite)
                      const older = versions
                        .slice(idx + 1)
                        .find(p => !(p.change_type === 'auto-updated' && p.pending));
                      if (!older) return null;
                      return (
                        <Tooltip title={t('page.wiki.diff.view')}>
                          <Button
                            size='small'
                            type='text'
                            className='px-1'
                            icon={<DiffOutlined />}
                            onClick={() => {
                              setDiffPair({ older, newer: v });
                            }}
                          />
                        </Tooltip>
                      );
                    })()}
                    {/* the newest version is the live content — nothing to
                        restore back to */}
                    {idx > 0 && (
                      <Popconfirm
                        title={t('page.wiki.article.versionRestoreConfirm', { version: v.version })}
                        onConfirm={() => {
                          if (!id) return;
                          restoreWikiArticleVersion(id, v.version).then(res => {
                            if (res?.restored) {
                              window.$message?.success(t('page.wiki.article.versionRestoreDone', { version: v.version }));
                            }
                            openVersions();
                            fetchArticle();
                          });
                        }}
                      >
                        <Tooltip title={t('page.wiki.article.versionRestore')}>
                          <Button size='small' type='text' className='px-1' icon={<RollbackOutlined />} />
                        </Tooltip>
                      </Popconfirm>
                    )}
                  </div>
                </div>
              </List.Item>
            )}
          />
        </Drawer>

        <Modal
          footer={null}
          open={Boolean(versionView)}
          title={versionView ? `v${versionView.version} · ${t(`page.wiki.changeType.${versionView.change_type}`)}` : ''}
          width={720}
          onCancel={() => setVersionView(null)}
        >
          {versionView && <Markdown content={versionView.content} />}
        </Modal>

        <Modal
          footer={null}
          open={Boolean(diffPair)}
          width={720}
          title={
            diffPair ? t('page.wiki.diff.vsPrev', { older: diffPair.older.version, newer: diffPair.newer.version }) : ''
          }
          onCancel={() => setDiffPair(null)}
        >
          {diffPair && (
            <div className='text-xs font-mono'>
              <div className='mb-2 flex gap-4 text-gray-400'>
                <span>
                  <span className='mr-1 inline-block h-10px w-10px bg-[var(--ant-color-success)]' />
                  {t('page.wiki.diff.added', { count: currentDiff.filter(l => l.type === 'add').length })}
                </span>
                <span>
                  <span className='mr-1 inline-block h-10px w-10px bg-[var(--ant-color-error)]' />
                  {t('page.wiki.diff.removed', { count: currentDiff.filter(l => l.type === 'del').length })}
                </span>
              </div>
              <div
                className='max-h-480px overflow-auto border rounded border-solid'
                style={{ borderColor: 'var(--ant-color-border)' }}
              >
                {currentDiff.map((line, i) => (
                  <div
                    className='whitespace-pre-wrap px-2'
                    key={i}
                    style={{
                      background:
                        line.type === 'add'
                          ? 'var(--ant-color-success-bg)'
                          : line.type === 'del'
                            ? 'var(--ant-color-error-bg)'
                            : undefined,
                      color:
                        line.type === 'add'
                          ? 'var(--ant-color-success)'
                          : line.type === 'del'
                            ? 'var(--ant-color-error)'
                            : undefined
                    }}
                  >
                    {line.type === 'add' ? '+ ' : line.type === 'del' ? '- ' : '  '}
                    {line.text}
                  </div>
                ))}
              </div>
            </div>
          )}
        </Modal>

        <AIEditModal
          articleId={id || ''}
          open={aiEditOpen}
          onApplied={fetchArticle}
          onClose={() => {
            setAiEditOpen(false);
          }}
        />
      </div>
    </WikiShell>
  );
}
