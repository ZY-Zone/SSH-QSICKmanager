/* 自绘下拉菜单。
 *
 * 原生 <select> 的弹层由系统绘制，和毛玻璃界面完全不搭；这里保留原生 select 作为
 * 真值来源（代码里仍然读 .value / 监听 change），只在它上面盖一层自己的按钮与列表。
 */
"use strict";

function enhanceSelects(root = document) {
  for (const select of root.querySelectorAll("select:not([data-enhanced])")) {
    select.dataset.enhanced = "1";
    const wrapper = document.createElement("div");
    wrapper.className = "select";
    if (select.disabled) wrapper.dataset.disabled = "1";

    const trigger = document.createElement("button");
    trigger.type = "button";
    trigger.className = "select-trigger";
    trigger.innerHTML = '<span class="select-label"></span><span class="select-caret">▾</span>';

    const popup = document.createElement("div");
    popup.className = "select-popup";
    popup.hidden = true;

    const label = trigger.querySelector(".select-label");
    let sync = () => {};

    // rebuild 读当前 <select> 的 options 重建弹层：向导会按步骤重写 innerHTML，
    // 只在初始化时建一次会留下过期选项。
    const rebuild = () => {
      popup.innerHTML = "";
      for (const option of select.options) {
        const item = document.createElement("button");
        item.type = "button";
        item.className = "select-option";
        item.dataset.value = option.value;
        item.textContent = option.textContent;
        item.onclick = () => {
          select.value = option.value;
          select.dispatchEvent(new Event("change", { bubbles: true }));
          sync();
          close();
        };
        popup.appendChild(item);
      }
      sync();
    };
    select.__rebuild = rebuild;
    sync = () => {
      const current = select.selectedOptions[0];
      label.textContent = current ? current.textContent : "";
      for (const item of popup.children) {
        item.classList.toggle("active", item.dataset.value === select.value);
      }
      wrapper.dataset.disabled = select.disabled ? "1" : "";
      // 原生 select 被 hidden 时，自绘控件也要跟着隐藏（向导里按步骤切换）。
      wrapper.hidden = select.hidden;
      if (select.disabled) close();
    };
    const open = () => {
      if (select.disabled) return;
      popup.hidden = false;
      wrapper.dataset.open = "1";
      // 先把锚点放到页面上再定位，否则 getBoundingClientRect 全是 0。
      requestAnimationFrame(() => {
        const rect = trigger.getBoundingClientRect();
        const height = popup.getBoundingClientRect().height;
        const width = Math.max(Math.round(rect.width), 150);
        const below = window.innerHeight - rect.bottom;
        // 夹到视口内：靠右的下拉不能伸出右边。
        const left = Math.min(Math.max(8, Math.round(rect.left)), window.innerWidth - width - 8);
        popup.style.left = left + "px";
        popup.style.width = width + "px";
        if (below < height + 8) {
          popup.style.top = Math.max(8, Math.round(rect.top - height - 6)) + "px";
          popup.dataset.up = "1";
        } else {
          popup.style.top = Math.round(rect.bottom + 6) + "px";
          popup.dataset.up = "";
        }
      });
    };
    const close = () => {
      popup.hidden = true;
      wrapper.dataset.open = "";
    };

    trigger.onclick = (event) => {
      event.stopPropagation();
      if (wrapper.dataset.open === "1") close();
      else open();
    };
    popup.onclick = (event) => event.stopPropagation();

    select.parentNode.insertBefore(wrapper, select);
    wrapper.appendChild(trigger);
    wrapper.appendChild(select);
    // 弹层挂到 body：卡片上的 backdrop-filter 会让 position:fixed 相对卡片定位，
    // 挂在卡片里弹层就会跑到屏幕外（实测 left 被算成 2494）。
    document.body.appendChild(popup);
    select.classList.add("select-native");
    select.tabIndex = -1;

    rebuild();
    // 外部（轮询/接口）改 select.value 时，标签和选中项跟着变。
    setInterval(sync, 400);
  }
}

// 弹层挂在 body 下会更好定位；这里直接追加到 body，window 尺寸变化时重算。
document.addEventListener("click", () => {
  for (const popup of document.querySelectorAll(".select-popup:not([hidden])")) {
    popup.hidden = true;
    const wrapper = popup.closest(".select");
    if (wrapper) wrapper.dataset.open = "";
  }
});
window.addEventListener("resize", () => {
  for (const popup of document.querySelectorAll(".select-popup:not([hidden])")) {
    popup.hidden = true;
  }
});


// refreshSelect 在调用方重写了 <select> 的 options 之后调用，重建自绘弹层。
function refreshSelect(select) {
  if (select && typeof select.__rebuild === "function") select.__rebuild();
}
