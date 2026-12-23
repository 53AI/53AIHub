import { act, render, screen } from "@testing-library/react";
import { createRef } from "react";
import { describe, expect, it } from "vitest";
import { ChatConfigProvider } from "../../../../packages/shared-business/src/chat/i18n";
import Chunk, { type ChunkRef } from "../../../../packages/shared-business/src/chat/components/source/popups/Chunk";

describe("Chunk web search popup", () => {
  it("shows a stable icon and page title without a remote library icon", async () => {
    const ref = createRef<ChunkRef>();
    render(
      <ChatConfigProvider lang="zh-cn">
        <Chunk ref={ref} />
      </ChatConfigProvider>,
    );

    await act(async () => {
      ref.current?.setLibraryInfo({
        chunk_id: "web-1",
        chunk_type: "web_page",
        file_name: "Example search result",
        file_path: "https://example.com/article",
        content: "Search summary",
      });
    });

    expect(await screen.findByRole("heading", { name: "Example search result" })).toBeTruthy();
    expect(document.querySelector(".ant-popover .ant-popover-content img")).toBeNull();
  });

  it("treats a document chunk in a web_search message as knowledge, not as an external page", async () => {
    const ref = createRef<ChunkRef>();
    render(
      <ChatConfigProvider lang="zh-cn">
        <Chunk ref={ref} />
      </ChatConfigProvider>,
    );

    await act(async () => {
      // 消息级类型是 web_search，但这条 chunk 本身是知识库文档
      ref.current?.setLibraryInfo(
        {
          chunk_id: "doc-1",
          chunk_type: "knowledge",
          source_type: "document",
          file_name: "电梯自行检测管理程序",
          file_path: "/特种设备业务类/电梯自行检测管理程序.docx.md",
          library_id: "qdA31J",
          library_name: "广东特检业务知识库",
          content: "4.10 报告有关情况",
        },
        "web_search",
      );
    });

    expect(await screen.findAllByText("广东特检业务知识库")).not.toHaveLength(0);
    // 服务器文件路径不能当原文外链
    expect(screen.queryByText("查看原文")).toBeNull();
  });
});
