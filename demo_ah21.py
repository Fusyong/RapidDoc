# Copyright (c) Opendatalab. All rights reserved.
"""
ah21 定制入口：对齐当前官方 demo/demo.py 与 RapidDoc 的管线调用。

保留的 ah21 行为：
- layered_pdf_pypdf_ah21：双层 PDF，支持 CJK 字体和忽略指定 block
- 输出目录不按 parse_method 再套一层
- lang、页码标记、脚注、图片内文字（image_config.ocr_enable）

脚注和页码已经写进上游 pipeline_middle_json_mkcontent.union_make，
这里直接调用上游函数，并传入 include_footnotes / include_page_numbers。
"""
import copy
import json
import os
import sys
import time
from pathlib import Path
from dotenv import load_dotenv

load_dotenv()
# ============== 设备配置 ==============
# 使用默认 GPU（cuda:0）
# os.environ['RAPID_DOC_DEVICE_MODE'] = "cuda"
# # 或指定 GPU 编号，例如使用第二块 GPU（cuda:1）
# os.environ['RAPID_DOC_DEVICE_MODE'] = "cuda:1"
# os.environ['MINERU_LAYOUT_ORIGINAL_IMAGE'] = "true"
# 是否启用图片方向矫正，开启后，可以自动识别并矫正 90°、270°的图片
# os.environ['USE_DOC_ORIENTATION_CLASSIFY'] = "true"
# # 模型文件存储目录
# os.environ['RAPID_MODELS_DIR'] = r'D:\CodeProjects\doc\RapidAI\models' #模型文件存储目录，如果不设置会默认下载到rapid_doc项目里面
from loguru import logger

from rapid_doc.data.data_reader_writer import FileBasedDataWriter
from rapid_doc.utils.draw_bbox import draw_layout_bbox, draw_span_bbox
from rapid_doc.utils.layered_pdf_pypdf_ah21 import create_layered_searchable_pdf
from rapid_doc.utils.enum_class import MakeMode
from rapid_doc.utils.config_reader import get_processing_window_size
from rapid_doc.utils.guess_suffix_or_lang import guess_suffix_by_bytes
from rapid_doc.cli.common import (
    convert_pdf_bytes_to_bytes_by_pypdfium2,
    docx_suffixes,
    image_suffixes,
    office_suffixes,
    pdf_suffixes,
    pptx_suffixes,
    prepare_env,
    read_fn,
    xlsx_suffixes,
)

# 上游 image_suffixes 用 tiff；Windows 上常见的 .tif 按 tiff 读。
SUFFIX_ALIASES = {"tif": "tiff"}


def prepare_env(output_dir, pdf_file_name, parse_method=None):
    """创建输出目录：output_dir/pdf_file_name（不再按 parse_method 分子目录）。"""
    local_md_dir = str(os.path.join(output_dir, pdf_file_name))
    local_image_dir = os.path.join(local_md_dir, "images")
    os.makedirs(local_image_dir, exist_ok=True)
    os.makedirs(local_md_dir, exist_ok=True)
    return local_image_dir, local_md_dir


def _resolve_cjk_font_path() -> str | None:
    """CJK 字体：AH21_CJK_FONT → 常见系统字体 → None。"""
    env_font = os.getenv("AH21_CJK_FONT", "").strip()
    if env_font and os.path.isfile(env_font):
        return env_font
    windir = os.environ.get("WINDIR", r"C:\Windows")
    candidates = [
        os.path.join(windir, "Fonts", name)
        for name in (
            "msyh.ttc",      # 微软雅黑
            "msyhbd.ttc",
            "simsun.ttc",    # 宋体
            "simhei.ttf",    # 黑体
            "NotoSansCJK-Regular.ttc",
            "SourceHanSansSC-Regular.otf",
        )
    ]
    for path in candidates:
        if os.path.isfile(path):
            return path
    logger.warning(
        "未找到 CJK 字体（可设置环境变量 AH21_CJK_FONT）。"
        "双层 PDF 中文可能显示异常。"
    )
    return None


from rapid_doc.backend.office.office_analyze import office_analyze
from rapid_doc.backend.office.office_middle_json_mkcontent import union_make as office_union_make
from rapid_doc.backend.pipeline.pipeline_analyze import doc_analyze as pipeline_doc_analyze
from rapid_doc.backend.pipeline.pipeline_middle_json_mkcontent import union_make as pipeline_union_make
from rapid_doc.backend.pipeline.model_json_to_middle_json import result_to_middle_json as pipeline_result_to_middle_json


def supported_extensions() -> set[str]:
    """GUI 和命令行共用的可解析扩展名，与上游 read_fn 一致。"""
    names = pdf_suffixes + image_suffixes + office_suffixes
    extensions = {f".{name}" for name in names}
    extensions.update(f".{alias}" for alias in SUFFIX_ALIASES)
    return extensions


def _canonical_suffix(path: Path) -> str:
    suffix = path.suffix.lower().lstrip(".")
    return SUFFIX_ALIASES.get(suffix, suffix)


def _output_file_name(path: Path) -> str:
    """PDF、图片仍用主文件名。Office 带上后缀，避免 doc 与 docx 等同名文件互相覆盖。"""
    suffix = _canonical_suffix(path)
    if suffix in office_suffixes:
        return f"{path.stem}.{suffix}"
    return path.stem


def _read_supported(path: Path) -> bytes:
    suffix = _canonical_suffix(path)
    known = set(pdf_suffixes + image_suffixes + office_suffixes)
    if suffix not in known:
        raise ValueError(
            f"不支持的文件类型：{path.name}。"
            f"可解析 PDF、图片（{'/'.join(image_suffixes)}）"
            f"和 Office（{'/'.join(office_suffixes)}）。"
        )
    if path.suffix.lower().lstrip(".") in SUFFIX_ALIASES:
        return read_fn(path, file_suffix=suffix)
    return read_fn(path)


def _normalize_lang_list(lang: str | list[str] | None, n_docs: int) -> list[str] | None:
    """将 lang 归一化为与文档数等长的列表；None 表示使用管线默认。"""
    if lang is None:
        return None
    if isinstance(lang, str):
        return [lang] * n_docs
    if len(lang) != n_docs:
        raise ValueError(
            f"lang 为列表时须与文档数量一致：len(lang)={len(lang)}，文档数={n_docs}"
        )
    return list(lang)


def do_parse(
    output_dir,  # Output directory for storing parsing results
    pdf_file_names: list[str],  # List of PDF file names to be parsed
    pdf_bytes_list: list[bytes],  # List of PDF bytes to be parsed
    parse_method="auto",  # The method for parsing PDF, default is 'auto'
    p_formula_enable=True,  # Enable formula parsing
    p_table_enable=True,  # Enable table parsing
    f_draw_layout_bbox=True,  # Whether to draw layout bounding boxes
    f_draw_span_bbox=True,  # Whether to draw span bounding boxes
    f_create_layered_pdf=True,  # Whether to create layered PDF (ah21)
    f_dump_md=True,  # Whether to dump markdown files
    f_dump_middle_json=False,  # Whether to dump middle JSON files
    f_dump_model_output=False,  # Whether to dump model output files
    f_dump_orig_pdf=False,  # Whether to dump original PDF files
    f_dump_content_list=False,  # Whether to dump content list files
    f_dump_md_html=False,  # Whether to convert markdown to HTML
    f_dump_md_docx=False,  # Whether to convert markdown to docx (via Pandoc)
    f_make_md_mode=MakeMode.MM_MD,  # The mode for making markdown content, default is MM_MD
    start_page_id=0,  # Start page ID for parsing, default is 0
    end_page_id=None,  # End page ID for parsing, default is None (parse all pages until the end of the document)
    f_include_footnotes=True,  # Whether to include footnotes in markdown output (ah21)
    f_include_page_numbers=True,  # Whether to include page number markers in markdown output (ah21)
    lang: str | list[str] | None = None,  # 单文档 str / 多文档等长 list；None=管线默认 ch
):
    layout_config, ocr_config, formula_config, table_config, checkbox_config, image_config = _build_config()
    need_remove_index = _process_office_doc(
        output_dir,
        pdf_file_names=pdf_file_names,
        pdf_bytes_list=pdf_bytes_list,
        f_dump_md=f_dump_md,
        f_dump_middle_json=f_dump_middle_json,
        f_dump_model_output=f_dump_model_output,
        f_dump_orig_file=f_dump_orig_pdf,
        f_dump_content_list=f_dump_content_list,
        f_make_md_mode=f_make_md_mode,
        f_dump_md_html=f_dump_md_html,
        f_dump_md_docx=f_dump_md_docx,
    )
    for index in sorted(need_remove_index, reverse=True):
        del pdf_bytes_list[index]
        del pdf_file_names[index]
    if not pdf_bytes_list:
        if not need_remove_index:
            logger.warning("No valid PDF or image files to process.")
        return

    for idx, pdf_bytes in enumerate(pdf_bytes_list):
        if start_page_id !=0 or end_page_id is not None:
            new_pdf_bytes = convert_pdf_bytes_to_bytes_by_pypdfium2(pdf_bytes, start_page_id, end_page_id)
            pdf_bytes_list[idx] = new_pdf_bytes
    pdf_pages_batch = get_processing_window_size(default=64)
    lang_list = _normalize_lang_list(lang, len(pdf_bytes_list))

    _process_pipeline_docs_in_batches(
        output_dir=output_dir,
        pdf_file_names=pdf_file_names,
        pdf_bytes_list=pdf_bytes_list,
        parse_method=parse_method,
        p_formula_enable=p_formula_enable,
        p_table_enable=p_table_enable,
        f_draw_layout_bbox=f_draw_layout_bbox,
        f_draw_span_bbox=f_draw_span_bbox,
        f_dump_md=f_dump_md,
        f_dump_middle_json=f_dump_middle_json,
        f_dump_model_output=f_dump_model_output,
        f_dump_orig_pdf=f_dump_orig_pdf,
        f_dump_content_list=f_dump_content_list,
        f_dump_md_html=f_dump_md_html,
        f_dump_md_docx=f_dump_md_docx,
        f_make_md_mode=f_make_md_mode,
        layout_config=layout_config,
        ocr_config=ocr_config,
        formula_config=formula_config,
        table_config=table_config,
        checkbox_config=checkbox_config,
        image_config=image_config,
        pdf_pages_batch=pdf_pages_batch,
        f_create_layered_pdf=f_create_layered_pdf,
        f_include_footnotes=f_include_footnotes,
        f_include_page_numbers=f_include_page_numbers,
        lang_list=lang_list,
    )


def _process_pipeline_docs_in_batches(
        output_dir,
        pdf_file_names,
        pdf_bytes_list,
        parse_method,
        p_formula_enable,
        p_table_enable,
        f_draw_layout_bbox,
        f_draw_span_bbox,
        f_dump_md,
        f_dump_middle_json,
        f_dump_model_output,
        f_dump_orig_pdf,
        f_dump_content_list,
        f_dump_md_html,
        f_dump_md_docx,
        f_make_md_mode,
        layout_config,
        ocr_config,
        formula_config,
        table_config,
        checkbox_config,
        image_config,
        pdf_pages_batch,
        f_create_layered_pdf=True,
        f_include_footnotes=True,
        f_include_page_numbers=True,
        lang_list=None,
):
    local_image_dirs = []
    local_md_dirs = []
    image_writers = []
    md_writers = []
    for pdf_file_name in pdf_file_names:
        local_image_dir, local_md_dir = prepare_env(output_dir, pdf_file_name, parse_method)
        local_image_dirs.append(local_image_dir)
        local_md_dirs.append(local_md_dir)
        image_writers.append(FileBasedDataWriter(local_image_dir))
        md_writers.append(FileBasedDataWriter(local_md_dir))

    tmp_start_page_id = 0
    batch_idx = 0
    middle_json_list = [None] * len(pdf_bytes_list)
    model_json_list = [[] if f_dump_model_output else None for _ in pdf_bytes_list]
    finished = [False] * len(pdf_bytes_list)

    while not all(finished):
        active_indexes = [idx for idx, is_finished in enumerate(finished) if not is_finished]
        active_pdf_bytes_list = [pdf_bytes_list[idx] for idx in active_indexes]
        active_lang_list = (
            [lang_list[idx] for idx in active_indexes] if lang_list is not None else None
        )
        infer_results, all_image_lists, all_page_dicts, out_lang_list, ocr_enabled_list, file_end_list = pipeline_doc_analyze(
            active_pdf_bytes_list,
            lang_list=active_lang_list,
            parse_method=parse_method,
            formula_enable=p_formula_enable,
            table_enable=p_table_enable,
            layout_config=layout_config,
            ocr_config=ocr_config,
            formula_config=formula_config,
            table_config=table_config,
            checkbox_config=checkbox_config,
            start_page_id=tmp_start_page_id,
            end_page_id=None,
            pdf_pages_batch=pdf_pages_batch,
            image_config=image_config,
        )

        for active_idx, model_list in enumerate(infer_results):
            original_idx = active_indexes[active_idx]
            if f_dump_model_output:
                model_json_list[original_idx].extend(copy.deepcopy(model_list))

            tmp_middle_json = pipeline_result_to_middle_json(
                model_list,
                all_image_lists[active_idx],
                all_page_dicts[active_idx],
                image_writers[original_idx],
                out_lang_list[active_idx],
                ocr_enabled_list[active_idx],
                p_formula_enable,
                ocr_config=ocr_config,
                image_config=image_config,
                batch_idx=batch_idx,
                pdf_pages_batch = pdf_pages_batch)
            if middle_json_list[original_idx] is None:
                middle_json_list[original_idx] = tmp_middle_json
            else:
                middle_json_list[original_idx]["pdf_info"].extend(tmp_middle_json["pdf_info"])

            if file_end_list[active_idx]:
                pdf_file_name = pdf_file_names[original_idx]
                _process_output(
                    middle_json_list[original_idx]["pdf_info"],
                    pdf_bytes_list[original_idx],
                    pdf_file_name,
                    local_md_dirs[original_idx],
                    local_image_dirs[original_idx],
                    md_writers[original_idx],
                    f_draw_layout_bbox,
                    f_draw_span_bbox,
                    f_dump_orig_pdf,
                    f_dump_md,
                    f_dump_content_list,
                    f_dump_middle_json,
                    f_dump_model_output,
                    f_make_md_mode,
                    middle_json_list[original_idx],
                    model_json_list[original_idx],
                    process_mode="pipeline",
                    f_dump_md_html=f_dump_md_html,
                    f_dump_md_docx=f_dump_md_docx,
                    f_create_layered_pdf=f_create_layered_pdf,
                    f_include_footnotes=f_include_footnotes,
                    f_include_page_numbers=f_include_page_numbers,
                    layout_config=layout_config,
                )
                finished[original_idx] = True
            elif not model_list:
                logger.warning(f"No pages parsed for {pdf_file_names[original_idx]}, stop batch processing.")
                finished[original_idx] = True

        tmp_start_page_id += pdf_pages_batch
        batch_idx += 1


def _build_config():
    from rapidocr import EngineType as OCREngineType, OCRVersion, ModelType as OCRModelType
    from rapid_doc.model.layout.rapid_layout_self import ModelType as LayoutModelType
    from rapid_doc.model.formula.rapid_formula_self import ModelType as FormulaModelType, EngineType as FormulaEngineType
    from rapid_doc.model.table.rapid_table_self import ModelType as TableModelType, EngineType as TableEngineType
    from rapid_doc.model.custom.paddleocr_vl.paddleocr_vl import PaddleOCRVLTableModel, PaddleOCRVLOCRModel, PaddleOCRVLFormulaModel
    layout_config = {
        # "model_type": LayoutModelType.PP_DOCLAYOUTV3,
        # "conf_thresh": 0.4,
        # "batch_num": 1,
        # "model_dir_or_path": r"C:\ocr\models\ppmodel\layout\PP-DocLayoutV3\pp_doclayoutv3.onnx",
        # "markdown_ignore_labels": ["number", "footnote", "header", "header_image", "footer", "footer_image", "aside_text",],
        # 双层 PDF 文本层：不写入以下 block 类型的文字（与 markdown_ignore_labels 类似）
        # "layered_pdf_ignore_block_types": ["image_footnote", "table_footnote", "image_caption", "table_caption"],
        # CJK 字体：AH21_CJK_FONT 或自动探测系统字体
        "layered_pdf_cjk_font_path": _resolve_cjk_font_path(),
    }

    ocr_config = {
        # "custom_model": PaddleOCRVLOCRModel(),
        # "Det.model_path": r"C:\ocr\models\ppmodel\ocr\v4\ch_PP-OCRv4_det_infer\openvino\ch_PP-OCRv4_det_infer.onnx",
        # "Rec.model_path": r"C:\ocr\models\ppmodel\ocr\v4\ch_PP-OCRv4_rec_infer\openvino\ch_PP-OCRv4_rec_infer.onnx",
        # "Rec.rec_batch_num": 1,

        # ah21：可按需固定 OCR 版本
        # "Det.ocr_version": OCRVersion.PPOCRV6,
        # "Rec.ocr_version": OCRVersion.PPOCRV6,
        # "Det.model_type": OCRModelType.SERVER,
        # "Rec.model_type": OCRModelType.SERVER,

        # 新增的自定义参数
        # "engine_type": OCREngineType.ONNXRUNTIME, # 统一设置推理引擎
        # "Det.rec_batch_num": 8, # Det批处理大小

        # 文本检测框模式：auto（默认）、txt、ocr
        # "use_det_mode": 'auto' #（1、txt只会从pypdfium2获取文本框，保留pdf中的图片，2、ocr只会从OCR-det获取文本框，3、auto先从pypdfium2获取文本框，提取不到再使用OCR-det提取）
    }

    formula_config = {
        # "custom_model": PaddleOCRVLFormulaModel(),
        # "model_type": FormulaModelType.PP_FORMULANET_PLUS_M,
        # "engine_type": FormulaEngineType.ONNXRUNTIME,
        # "formula_level": 1, # 公式识别等级，默认为0，全识别。1:仅识别行间公式，行内公式不识别
        # "batch_num": 1,
        # "model_dir_or_path": r"C:\ocr\models\ppmodel\formula\PP-FormulaNet_plus-S\pp_formulanet_plus_s.onnx",
        # "dict_keys_path": "D:\CodeProjects\doc\RapidAI\model\pp_formulanet_plus_m_inference.yml", #yml字典路径（torch使用）
    }

    table_config = {
        # "use_rule_table": True, # 非 OCR PDF 的高置信度有线表格优先使用 PDFium 原生字符与矢量线解析
        # "rule_table_score_threshold": 0.90, # 规则 HTML 低于该分数时回退当前配置的表格模型
        # "custom_model": PaddleOCRVLTableModel(),
        # "force_ocr": False, # 表格文字，是否强制使用ocr，默认 False 根据 parse_method 来判断是否需要ocr还是从pdf中直接提取文本
        # 注：文字版pdf可以使用pypdfium2提取到表格内图片，扫描版或图片需要使用PP_DOCLAYOUT_PLUS_L/PP_DOCLAYOUTV2版面识别模型，才能识别到表格内的图片
        # "skip_text_in_image": True, # 是否跳过表格里图片中的文字（如表格单元格中嵌入的图片、图标、扫描底图等）

        # "model_type": TableModelType.SLANETPLUS,
        # "model_type": TableModelType.UNET_SLANET_PLUS,  # （默认） 有线表格使用unet，无线表格使用slanet_plus
        # "model_type": TableModelType.UNET_UNITABLE, # 有线表格使用unet，无线表格使用unitable
        # "model_type": TableModelType.UNITABLE,
        # "model_dir_or_path": "", #单个模型使用。如SLANET_PLUS、UNITABLE

        # "use_word_box": True, # 使用单字坐标匹配单元格，默认 True
        # "use_compare_table": False,  # 启用表格结果比较（同时跑有线/无线并比对），默认 False
        # "table_formula_enable": False, # 表格内公式识别
        # "table_image_enable": False, # 表格内图片识别
        # "extract_original_image": False # 是否提取表格内原始图片，默认 False
        # "cls.model_type": TableModelType.PADDLE_Q_CLS, # 表格分类模型
        # "cls.model_dir_or_path": "", # 表格分类模型地址
        # "unet.model_dir_or_path": "", # UNET表格模型地址
        # "unitable.model_dir_or_path": "", # UNITABLE表格模型地址
        # "slanet_plus.model_dir_or_path": "", # SLANET_PLUS表格模型地址

        # "engine_type": TableEngineType.ONNXRUNTIME,  # 统一设置推理引擎
    }

    checkbox_config = {
        # "checkbox_enable": True, # 是否识别复选框，默认不识别，基于opencv，有可能会误检
    }

    # 版面识别元素为图片的配置
    image_config = {
        "ocr_enable": True,  # 将图中文字输出到图片下方的折叠区，默认关闭

        # "extract_original_image": True, # 是否提取原始图片（使用 pypdfium2 提取原始图片。截图可能导致清晰度降低和边界丢失，默认关闭）
        # "extract_original_image_iou_thresh": 0.5, # 是否提取原始图片和版面识别的图片，bbox重叠度，默认0.9
    }
    return layout_config, ocr_config, formula_config, table_config, checkbox_config, image_config


def _process_office_doc(
        output_dir,
        pdf_file_names: list[str],
        pdf_bytes_list: list[bytes],
        f_dump_md=True,
        f_dump_middle_json=False,
        f_dump_model_output=False,
        f_dump_orig_file=False,
        f_dump_content_list=False,
        f_make_md_mode=MakeMode.MM_MD,
        f_dump_md_html=False,
        f_dump_md_docx=False,
):
    need_remove_index = []
    for i, file_bytes in enumerate(pdf_bytes_list):
        pdf_file_name = pdf_file_names[i]
        file_suffix = guess_suffix_by_bytes(file_bytes)
        if file_suffix in office_suffixes:

            need_remove_index.append(i)

            local_image_dir, local_md_dir = prepare_env(output_dir, pdf_file_name, f"office")
            image_writer, md_writer = FileBasedDataWriter(local_image_dir), FileBasedDataWriter(local_md_dir)
            middle_json, infer_result = office_analyze(
                file_bytes,
                image_writer=image_writer,
            )

            f_draw_layout_bbox = False
            f_draw_span_bbox = False
            pdf_info = middle_json["pdf_info"]

            _process_output(
                pdf_info, file_bytes, pdf_file_name, local_md_dir, local_image_dir,
                md_writer, f_draw_layout_bbox, f_draw_span_bbox, f_dump_orig_file,
                f_dump_md, f_dump_content_list, f_dump_middle_json, f_dump_model_output,
                f_make_md_mode, middle_json, infer_result, process_mode=file_suffix,
                f_dump_md_html=f_dump_md_html, f_dump_md_docx=f_dump_md_docx,
                f_create_layered_pdf=False,
            )

    return need_remove_index


def _process_output(
        pdf_info,
        pdf_bytes,
        pdf_file_name,
        local_md_dir,
        local_image_dir,
        md_writer,
        f_draw_layout_bbox,
        f_draw_span_bbox,
        f_dump_orig_pdf,
        f_dump_md,
        f_dump_content_list,
        f_dump_middle_json,
        f_dump_model_output,
        f_make_md_mode,
        middle_json,
        model_output=None,
        process_mode="pipeline",
        f_dump_md_html=False,
        f_dump_md_docx=False,
        f_create_layered_pdf=True,
        f_include_footnotes=True,
        f_include_page_numbers=True,
        layout_config=None,
):
    if isinstance(pdf_bytes, dict):
        pdf_bytes = pdf_bytes["pdf_bytes"]
    if process_mode == "pipeline":
        make_func = pipeline_union_make
    elif process_mode in office_suffixes:
        make_func = office_union_make
    else:
        raise Exception(f"Unknown process_mode: {process_mode}")

    """处理输出文件"""
    if f_draw_layout_bbox:
        draw_layout_bbox(pdf_info, pdf_bytes, local_md_dir, f"{pdf_file_name}_layout.pdf")

    if f_draw_span_bbox:
        draw_span_bbox(pdf_info, pdf_bytes, local_md_dir, f"{pdf_file_name}_span.pdf")

    if f_create_layered_pdf and process_mode in ["pipeline", "vlm"]:
        layout_config = layout_config or {}
        create_layered_searchable_pdf(
            pdf_info,
            pdf_bytes,
            local_md_dir,
            f"{pdf_file_name}_layered.pdf",
            layered_pdf_ignore_block_types=layout_config.get("layered_pdf_ignore_block_types"),
            layered_pdf_cjk_font_path=layout_config.get("layered_pdf_cjk_font_path"),
        )

    if f_dump_orig_pdf:
        if process_mode in ["pipeline", "vlm"]:
            md_writer.write(
                f"{pdf_file_name}_origin.pdf",
                pdf_bytes,
            )
        elif process_mode in office_suffixes:
            md_writer.write(
                f"{pdf_file_name}_origin.{process_mode}",
                pdf_bytes,
            )

    image_dir = str(os.path.basename(local_image_dir))

    if f_dump_md:
        if process_mode == "pipeline":
            md_content_str = make_func(
                pdf_info,
                f_make_md_mode,
                image_dir,
                include_footnotes=f_include_footnotes,
                include_page_numbers=f_include_page_numbers,
            )
        else:
            md_content_str = make_func(pdf_info, f_make_md_mode, image_dir)
        if md_content_str is not None:
            md_writer.write_string(
                f"{pdf_file_name}.md",
                md_content_str if isinstance(md_content_str, str) else str(md_content_str),
            )

        # ===================== Markdown 转 HTML =====================
        if f_dump_md_html and md_content_str:
            try:
                from rapid_doc.utils.markdown_to_html import markdown_to_html
                html_path = os.path.join(local_md_dir, f"{pdf_file_name}.html")
                markdown_to_html(
                    md_content_str,
                    output_path=html_path,
                    title=pdf_file_name,
                    image_base_path=local_md_dir,  # 图片相对于md目录
                    embed_images=False,  # 不嵌入图片，保持引用
                )
            except ImportError as e:
                logger.warning(f"Markdown转HTML失败: {e}")
            except Exception as e:
                logger.error(f"Markdown转HTML失败: {e}")

        # ===================== Markdown 转 docx (via Pandoc) =====================
        if f_dump_md_docx and md_content_str:
            try:
                from rapid_doc.utils.markdown_to_word import markdown_to_docx
                md_docx_path = os.path.join(local_md_dir, f"{pdf_file_name}_md.docx")
                markdown_to_docx(
                    md_content_str,
                    output_path=md_docx_path,
                    image_base_path=local_md_dir,  # 图片相对于md目录
                )
            except ImportError as e:
                logger.warning(f"Markdown转docx失败: {e}")
            except Exception as e:
                logger.error(f"Markdown转docx失败: {e}")

    if f_dump_content_list:
        content_list = make_func(pdf_info, MakeMode.CONTENT_LIST, image_dir)
        md_writer.write_string(
            f"{pdf_file_name}_content_list.json",
            json.dumps(content_list, ensure_ascii=False, indent=4),
        )
        if process_mode != "pipeline":
            content_list_v2 = make_func(pdf_info, MakeMode.CONTENT_LIST_V2, image_dir)
            md_writer.write_string(
                f"{pdf_file_name}_content_list_v2.json",
                json.dumps(content_list_v2, ensure_ascii=False, indent=4),
            )

    if f_dump_middle_json:
        md_writer.write_string(
            f"{pdf_file_name}_middle.json",
            json.dumps(middle_json, ensure_ascii=False, indent=4),
        )

    if f_dump_model_output:
        md_writer.write_string(
            f"{pdf_file_name}_model.json",
            json.dumps(model_output, ensure_ascii=False, indent=4),
        )

    logger.info(f"local output dir is {local_md_dir}")


def parse_doc(
        path_list: list[Path],
        output_dir,
        method="auto",
        start_page_id=0,  # Start page ID for parsing, default is 0
        end_page_id=None,  # End page ID for parsing, default is None (parse all pages until the end of the document)
        f_include_footnotes=True,  # Whether to include footnotes in markdown output, default is True
        f_include_page_numbers=True,  # Whether to include page number markers in markdown output, default is True
        lang: str | list[str] | None = None,
):
    """
        Parameter description:
        path_list: 待解析文件。支持 PDF、图片，以及 doc/docx、ppt/pptx、xls/xlsx/xlsm。
        output_dir: Output directory for storing parsing results.
        method: PDF 与图片的解析方式。Office 走原生解析，不使用该参数。
            auto: Automatically determine the method based on the file type.
            txt: Use text extraction method.
            ocr: Use OCR method for image-based PDFs.
            Without method specified, 'auto' will be used by default.
        lang: OCR/版面管线语言代码（如 ch、en）；多文件时传入与 path_list 等长的列表；None 时使用管线默认（通常为 ch）。Office 不使用该参数。
    """
    try:
        file_name_list = []
        pdf_bytes_list = []
        for path in path_list:
            path = Path(path)
            file_name_list.append(_output_file_name(path))
            pdf_bytes_list.append(_read_supported(path))
        do_parse(
            output_dir=output_dir,
            pdf_file_names=file_name_list,
            pdf_bytes_list=pdf_bytes_list,
            parse_method=method,
            start_page_id=start_page_id,
            end_page_id=end_page_id,
            f_include_footnotes=f_include_footnotes,
            f_include_page_numbers=f_include_page_numbers,
            lang=lang,
        )
    except Exception:
        logger.exception(f"解析失败：{path_list}")
        raise


def collect_files(directory: Path, suffixes: set[str]) -> list[Path]:
    """收集目录下指定后缀的文件，递归查找。与官方 demo 相同。"""
    if not directory.exists() or not directory.is_dir():
        return []

    return [
        file_path
        for file_path in directory.rglob("*")
        if file_path.is_file() and file_path.suffix.lower() in suffixes
    ]


if __name__ == "__main__":
    repo_root = Path(__file__).resolve().parent
    demo_dir = repo_root / "demo"
    output_dir = demo_dir / "output_ah21"

    # 传入路径时只处理这些文件；否则按官方 demo 的目录收集样例。
    # 当前仓库的 Office 样例在 demo/ms_office_docs，官方 demo.py 仍写的是 docx/pptx/xlsx。
    if len(sys.argv) > 1:
        doc_path_list = [Path(arg) for arg in sys.argv[1:]]
    else:
        image_exts = {f".{name}" for name in image_suffixes} | {".tif"}
        office_exts = {f".{name}" for name in office_suffixes}
        dir_suffix_map = {
            demo_dir / "pdfs": {f".{name}" for name in pdf_suffixes},
            demo_dir / "docx": {f".{name}" for name in docx_suffixes},
            demo_dir / "pptx": {f".{name}" for name in pptx_suffixes},
            demo_dir / "xlsx": {f".{name}" for name in xlsx_suffixes},
            demo_dir / "images": image_exts,
            demo_dir / "ms_office_docs": office_exts,
        }
        doc_path_list = []
        for directory, suffixes in dir_suffix_map.items():
            doc_path_list.extend(collect_files(directory, suffixes))

    if not doc_path_list:
        raise SystemExit("没有找到可解析文件。用法：python demo_ah21.py <文件> ...")

    # 运行方式：auto / txt / ocr
    method = "auto"
    # 语言：ch chinese_cht en korean japan ta te ka；None 时管线默认 ch
    lang = "ch"
    for doc_path in doc_path_list:
        start_time = time.time()
        try:
            parse_doc([doc_path], output_dir, method=method, lang=lang)
        except Exception as exc:
            print(f"{doc_path.name} 失败: {exc}")
            continue
        print(f"{doc_path.name} 总运行时间: {time.time() - start_time:.2f}秒")
