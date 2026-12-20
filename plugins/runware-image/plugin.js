function manifest() { return {"id":"runware-image","version":"1.0.0","modality":"image","endpoints":["/v1/images/generations","/v1/images/edits"],"async":true,"poll_interval_ms":3000,"timeout_sec":900}; }

function base(ctx) { return String(ctx.provider.base_url || "").replace(/\/+$/, ""); }
function versioned(ctx, version) {
  var root = base(ctx);
  return root.slice(-version.length) === version ? root : root + version;
}
function bad(code) { return {status: "failed", error_code: code}; }
function working(id) { return {status: "in_progress", upstream_task_id: String(id)}; }
function waiting() { return {status: "in_progress"}; }
function good(response) { return response.status >= 200 && response.status < 300; }
function call(method, url, headers, data, precise) {
  return host.http.request({method: method, url: url, headers: headers, preserve_json_numbers: !!precise,
    content_type: data === undefined ? "" : "application/json", body: data === undefined ? "" : JSON.stringify(data)});
}
function unpack(response) { return good(response) ? JSON.parse(response.body || "{}") : null; }
function bearer(ctx) { return {Authorization: "Bearer " + ctx.provider.api_key}; }
function pending(url, type, key, array, meta, mode) {
  return {url: url, content_type: type, result_key: key, array_mode: !!array, metadata: meta || {}, auth_mode: mode || ""};
}
function result(ctx, media, usage, extra) {
  if (!media.length) return bad("missing_media");
  var out = extra || {};
  out.model = ctx.model;
  return {status: "completed", result: out, pending_media: media, usage: usage};
}

function taskUUID(ctx) {
  var hex=host.crypto.sha256Hex(ctx.request_id || "contract-runware");
  return hex.slice(0,8)+"-"+hex.slice(8,12)+"-4"+hex.slice(13,16)+"-8"+hex.slice(17,20)+"-"+hex.slice(20,32);
}
function sumDigits(left,right) {
  var carry=0, out="";
  for (var i=left.length-1,j=right.length-1;i>=0 || j>=0 || carry;i--,j--) {
    var next=(i>=0 ? left.charCodeAt(i)-48 : 0)+(j>=0 ? right.charCodeAt(j)-48 : 0)+carry;
    out=String(next%10)+out;
    carry=Math.floor(next/10);
  }
  return out || "0";
}
function costMicro(value) {
  var match=/^(\d+)(?:\.(\d+))?(?:e([+-]?\d+))?$/i.exec(String(value));
  if (!match || match[0].length>80) throw new Error("invalid Runware cost");
  var digits=match[1]+(match[2] || "");
  var point=match[1].length+Number(match[3] || 0)+6;
  if (point>80 || point< -80) throw new Error("invalid Runware cost exponent");
  if (point<0) return "0";
  var whole=digits.slice(0,point) || "0";
  while (whole.length<point) whole+="0";
  whole=whole.replace(/^0+(?=\d)/,"");
  return point<digits.length && digits.charAt(point)>="5" ? sumDigits(whole,"1") : whole;
}
function rw(ctx, task) {
  var data=unpack(call("POST",versioned(ctx,"/v1"),bearer(ctx),[task],true));
  if (!data) return null;
  var failed=(data.errors || []).some(function (item) {return !item.taskUUID || item.taskUUID===task.taskUUID;});
  if (failed) return null;
  return (data.data || []).filter(function (item) {return item.taskUUID===task.taskUUID;});
}
function submit(ctx) {
  var id=taskUUID(ctx);
  var payload=task(ctx);
  if (!payload) return bad("invalid_request");
  payload.taskUUID=id;
  payload.includeCost=true;
  payload.deliveryMethod="async";
  var items=rw(ctx,payload);
  return items && items.length ? completed(ctx,items) || working(id) : bad("upstream_submit");
}
function poll(ctx) {
  var items=rw(ctx,{taskType:"getResponse",taskUUID:ctx.upstream_task_id});
  if (!items || items.some(function (item) {return item.status==="failed" || item.status==="error";})) return bad("upstream_poll");
  return completed(ctx,items) || waiting();
}
function totalCost(items) {
  var total=items.reduce(function (v,item) {return item.cost===undefined ? v : sumDigits(v,costMicro(item.cost));},"0");
  if (total.length>19 || total.length===19 && total>"9223372036854775807") throw new Error("supplier cost exceeds integer range");
  return total;
}

function task(ctx) {
  var req=ctx.request || {}, op=(ctx.route_config || {}).operation || "imageInference";
  var refs=req.image || req.images || [];
  if (!Array.isArray(refs)) refs=[refs];
  if (op==="upscale") {
    if (refs.length!==1) return null;
    return {taskType:"upscale",model:ctx.upstream_model,inputs:{image:refs[0]},upscaleFactor:req.upscale_factor || 2,
      settings:req.prompt ? {positivePrompt:req.prompt} : undefined,outputType:"URL",outputFormat:req.output_format || "PNG"};
  }
  if (["imageInference","layered"].indexOf(op)<0) return null;
  if (ctx.endpoint==="/v1/images/edits" && !refs.length) return null;
  var body={model:ctx.upstream_model,taskType:"imageInference",positivePrompt:req.prompt,negativePrompt:req.negative_prompt,
    width:req.width,height:req.height,seed:req.seed,numberResults:req.n || 1,outputType:"URL",outputFormat:req.output_format || "PNG"};
  if (refs.length) body.inputs={referenceImages:refs};
  if (req.mask) {body.seedImage=refs[0];body.maskImage=req.mask;}
  if (op==="layered") {body.settings={layers:req.layers || 4};body.outputFormat=req.output_format || "TIFF";}
  return body;
}
function completed(ctx,items) {
  var images=items.filter(function (item) {return !!item.imageURL;});
  if (!images.length || items.some(function(item) {return item.status==="processing";})) return null;
  return result(ctx,images.map(function (item) {
    return pending(item.imageURL,"","data",true);
  }),{images:images.length,cost_micro:totalCost(images)});
}

module.exports = {manifest: manifest, submit: submit, poll: poll, cancel: function () { return {cancelled: false}; }, normalizeUsage: function (ctx) { return ctx.raw_usage || {}; }};
