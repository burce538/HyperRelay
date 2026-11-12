require('./release_node').releaseNode('RF01').catch(e=>{console.error(e.message);process.exitCode=1});
