package ui

const echoExtension = `wraith.tools.register("inspect",{
 description="inspect supplied text",parameters={type="object",additionalProperties=false,required={"message"},properties={message={type="string"}}},
 run=function(ctx)
  local id=ctx.invocation.id
  assert(ctx.data.job_id and ctx.data.directory)
  wraith.invocation.emit(id,{progress="working"})
  wraith.schedule(function() wraith.invocation.finish(id,{message=ctx.data.arguments.message}) end)
 end
})`
