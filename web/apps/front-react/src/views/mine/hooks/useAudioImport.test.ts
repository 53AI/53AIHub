import { describe, it, expect, vi, beforeEach } from 'vitest'
import { renderHook, act } from '@testing-library/react'

// Mocks 必须放在 import 被测模块之前
vi.mock('antd', () => ({
  message: {
    warning: vi.fn(),
    error: vi.fn(),
    success: vi.fn(),
  },
}))

// 只 mock 文案入口：`@/locales` 会经 shared-business 间接拉进 shared-components-react
// （那里需要完整 antd 的 Dropdown 等导出），只测上传钩子时没必要付这份代价。
vi.mock('@/locales', () => ({
  t: (key: string, params?: Record<string, unknown>) => {
    if (!params) return key
    const pairs = Object.entries(params).map(([k, v]) => `${k}=${v}`)
    return `${key} ${pairs.join(' ')}`
  },
}))

vi.mock('@/api/modules/recording', () => ({
  recordingApi: {
    importAudio: vi.fn(),
  },
}))

vi.mock('@/api/modules/files', () => ({
  default: {
    batchUploadFile: vi.fn(),
  },
}))

vi.mock('@/hooks/useBatchProgress', () => ({
  useBatchProgress: () => ({
    waitForComplete: vi.fn().mockResolvedValue(undefined),
  }),
}))

import { message } from 'antd'
import { recordingApi } from '@/api/modules/recording'
import filesApi from '@/api/modules/files'
import { useAudioImport } from './useAudioImport'

const mockEnsureLibraryId = vi.fn().mockResolvedValue('lib-1')
const mockOnSuccess = vi.fn()

// 构造一个指定 size 的 File（不实际分配 buffer）
const makeFile = (name: string, size: number): File => {
  const file = new File(['x'], name, { type: 'audio/mpeg' })
  Object.defineProperty(file, 'size', { value: size, configurable: true })
  return file
}

// 构造 fake FileList
const makeFileList = (files: File[]): FileList => {
  const list = {
    length: files.length,
    item: (i: number) => files[i],
    [Symbol.iterator]: function* () {
      for (const f of files) yield f
    },
  } as unknown as FileList
  for (let i = 0; i < files.length; i++) {
    ;(list as any)[i] = files[i]
  }
  return list
}

// 模拟 input change 事件
const makeChangeEvent = (files: File[]) =>
  ({
    target: { files: makeFileList(files), value: '' },
  }) as unknown as React.ChangeEvent<HTMLInputElement>

describe('useAudioImport — 文件大小上限校验', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockEnsureLibraryId.mockClear()
    mockOnSuccess.mockClear()
  })

  it('200MB 上限：单文件 > 上限时跳过并弹 warning，不调 importAudio', async () => {
    const { result } = renderHook(() =>
      useAudioImport({
        ensureLibraryId: mockEnsureLibraryId,
        currentPath: '/',
        onSuccess: mockOnSuccess,
        // 不传 maxSize → 默认 200 MiB
      }),
    )

    await act(async () => {
      await result.current.handleFileChange(
        makeChangeEvent([makeFile('big.mp3', 250 * 1024 * 1024)]),
      )
    })

    expect(message.warning).toHaveBeenCalledTimes(1)
    const warned = (message.warning as any).mock.calls[0][0] as string
    expect(warned).toContain('size=200')
    expect(warned).toContain('big.mp3')
    expect(recordingApi.importAudio).not.toHaveBeenCalled()
    expect(mockOnSuccess).not.toHaveBeenCalled()
  })

  it('200MB 上限：恰等上限边界允许上传（上限语义是"不能大于"）', async () => {
    ;(recordingApi.importAudio as any).mockResolvedValue({
      batch_id: 'b1',
      upload_token: 't1',
      file_mappings: { '/ok.mp3': 'u1' },
    })

    const { result } = renderHook(() =>
      useAudioImport({
        ensureLibraryId: mockEnsureLibraryId,
        currentPath: '/',
        onSuccess: mockOnSuccess,
      }),
    )

    await act(async () => {
      await result.current.handleFileChange(
        makeChangeEvent([makeFile('ok.mp3', 200 * 1024 * 1024)]),
      )
    })

    expect(message.warning).not.toHaveBeenCalled()
    expect(recordingApi.importAudio).toHaveBeenCalledTimes(1)
  })

  it('调用方传入更小的 maxSize 时以调用方为准', async () => {
    const { result } = renderHook(() =>
      useAudioImport({
        ensureLibraryId: mockEnsureLibraryId,
        currentPath: '/',
        onSuccess: mockOnSuccess,
        maxSize: 10 * 1024 * 1024, // 10 MiB
      }),
    )

    await act(async () => {
      await result.current.handleFileChange(
        makeChangeEvent([makeFile('mid.mp3', 50 * 1024 * 1024)]),
      )
    })

    expect(message.warning).toHaveBeenCalledTimes(1)
    expect((message.warning as any).mock.calls[0][0]).toContain('size=10')
    expect(recordingApi.importAudio).not.toHaveBeenCalled()
  })

  it('多文件：仅越界文件被跳过，其余正常上传', async () => {
    ;(recordingApi.importAudio as any).mockResolvedValue({
      batch_id: 'b1',
      upload_token: 't1',
      file_mappings: {
        '/small.mp3': 'u1',
      },
    })

    const { result } = renderHook(() =>
      useAudioImport({
        ensureLibraryId: mockEnsureLibraryId,
        currentPath: '/',
        onSuccess: mockOnSuccess,
      }),
    )

    await act(async () => {
      await result.current.handleFileChange(
        makeChangeEvent([
          makeFile('big.mp3', 250 * 1024 * 1024),
          makeFile('small.mp3', 10 * 1024 * 1024),
        ]),
      )
    })

    expect(message.warning).toHaveBeenCalledTimes(1)
    expect(message.warning).toHaveBeenCalledWith(
      expect.stringContaining('big.mp3'),
    )
    expect(recordingApi.importAudio).toHaveBeenCalledTimes(1)
    expect(filesApi.batchUploadFile).toHaveBeenCalledTimes(1)
  })

  it('全部因超限被拒时，错误文案说清是超限而不是"没有有效音频"', async () => {
    const { result } = renderHook(() =>
      useAudioImport({
        ensureLibraryId: mockEnsureLibraryId,
        currentPath: '/',
        onSuccess: mockOnSuccess,
      }),
    )

    await act(async () => {
      await result.current.handleFileChange(
        makeChangeEvent([
          makeFile('a.mp3', 250 * 1024 * 1024),
          makeFile('b.mp3', 300 * 1024 * 1024),
        ]),
      )
    })

    expect(message.error).toHaveBeenCalledTimes(1)
    expect((message.error as any).mock.calls[0][0]).toContain(
      'file.file_exceed_only',
    )
    expect(recordingApi.importAudio).not.toHaveBeenCalled()
  })

  it('全部因格式不支持被拒时，仍走"没有有效音频"文案', async () => {
    const { result } = renderHook(() =>
      useAudioImport({
        ensureLibraryId: mockEnsureLibraryId,
        currentPath: '/',
        onSuccess: mockOnSuccess,
      }),
    )

    await act(async () => {
      await result.current.handleFileChange(
        makeChangeEvent([makeFile('a.txt', 1024), makeFile('b.pdf', 2048)]),
      )
    })

    expect(message.error).toHaveBeenCalledTimes(1)
    expect((message.error as any).mock.calls[0][0]).toContain(
      'mine.no_audio_to_import',
    )
    expect(recordingApi.importAudio).not.toHaveBeenCalled()
  })
})
