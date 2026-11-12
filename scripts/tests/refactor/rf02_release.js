require('./release_node').releaseNode('RF02').catch(e=>{console.error(e.message);process.exitCode=1});
